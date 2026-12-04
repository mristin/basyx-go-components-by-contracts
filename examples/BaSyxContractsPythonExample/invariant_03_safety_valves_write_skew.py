#!/usr/bin/env python3
# Copyright (C) 2026 the Eclipse BaSyx Authors and Fraunhofer IESE
#
# Permission is hereby granted, free of charge, to any person obtaining
# a copy of this software and associated documentation files (the
# "Software"), to deal in the Software without restriction, including
# without limitation the rights to use, copy, modify, merge, publish,
# distribute, sublicense, and/or sell copies of the Software, and to
# permit persons to whom the Software is furnished to do so, subject to
# the following conditions:
#
# The above copyright notice and this permission notice shall be
# included in all copies or substantial portions of the Software.
#
# THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
# EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
# MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
# NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
# LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
# OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
# WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
#
# SPDX-License-Identifier: MIT

"""
Keep at least one of two redundant shut-off valves closed, also under concurrency.

The submodel ``GasSupply`` has two valves in series, ``Valves.ValveA`` and
``Valves.ValveB``.
Its safety invariant: ``ValveA == "closed" or ValveB == "closed"``.

First, single writes: opening one valve is fine, opening the second is refused.

Then, concurrent writes: with both valves closed, two operators open *different*
valves at the same time. Each write on its own keeps the invariant, but together
they break it -- the classic "write skew". The server serializes the invariant
check per submodel, so in every round exactly one of the two writes succeeds.
"""

import json
import threading
from typing import Dict

import aas_core3_2.types as aas_types
from aas_client3_2 import errors, submodel_repository
from aas_client3_2 import http as aas_http

import common

ROUNDS = 20


def main() -> None:
    server = common.connect()
    submodel_id = common.unique_id("GasSupply")

    def set_valve(name: str, state: str, on_server: aas_http.Server = server) -> None:
        submodel_repository.patch_submodel_element_by_path_value_only(
            on_server,
            submodel_id,
            f"Valves.Valve{name}",
            aas_types.Property(
                id_short=f"Valve{name}",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=state,
            ),
        )

    with common.temporary_submodel(server, submodel_id):
        submodel_repository.post_submodel(
            server,
            aas_types.Submodel(
                id=submodel_id,
                id_short="GasSupply",
                qualifiers=[
                    aas_types.Qualifier(
                        type="Inv_OneValveClosed",
                        value_type=aas_types.DataTypeDefXSD.STRING,
                        kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                        semantic_id=aas_types.Reference(
                            type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                            keys=[
                                aas_types.Key(
                                    type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                    value="https://eclipse.dev/basyx/contracts/Invariant/1/0",
                                )
                            ],
                        ),
                        value=json.dumps(
                            {
                                "$or": [
                                    {
                                        "$eq": [
                                            {"$field": "$sme.Valves.ValveA#value"},
                                            {"$strVal": "closed"},
                                        ]
                                    },
                                    {
                                        "$eq": [
                                            {"$field": "$sme.Valves.ValveB#value"},
                                            {"$strVal": "closed"},
                                        ]
                                    },
                                ]
                            }
                        ),
                    )
                ],
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Valves",
                        value=[
                            aas_types.Property(
                                id_short="ValveA",
                                value_type=aas_types.DataTypeDefXSD.STRING,
                                value="closed",
                            ),
                            aas_types.Property(
                                id_short="ValveB",
                                value_type=aas_types.DataTypeDefXSD.STRING,
                                value="closed",
                            ),
                        ],
                    )
                ],
            ),
        )
        common.heading(f"Created {submodel_id}: both valves closed")

        common.attempt("Open valve A: valid", lambda: set_valve("A", "open"))
        common.attempt(
            "Open valve B: refused, both would be open", lambda: set_valve("B", "open")
        )
        common.attempt("Close valve A: valid", lambda: set_valve("A", "closed"))
        common.attempt("Open valve B: valid now", lambda: set_valve("B", "open"))
        common.attempt("Close valve B: valid", lambda: set_valve("B", "closed"))

        common.heading(f"Open A and B concurrently, {ROUNDS} rounds")
        accepted_per_round = []
        for _ in range(ROUNDS):
            barrier = threading.Barrier(2)
            outcomes: Dict[str, str] = {}

            def open_valve(name: str, barrier=barrier, outcomes=outcomes) -> None:
                own_server = common.connect()
                barrier.wait()
                try:
                    set_valve(name, "open", own_server)
                    outcomes[name] = "accepted"
                except errors.BadRequest:
                    outcomes[name] = "refused"

            threads = [
                threading.Thread(target=open_valve, args=(name,)) for name in "AB"
            ]
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join()

            valves = submodel_repository.get_submodel_element_by_path_value_only(
                server, submodel_id, "Valves"
            )
            assert isinstance(valves, dict)
            assert not (
                valves["ValveA"] == "open" and valves["ValveB"] == "open"
            ), "both valves are open!"
            accepted_per_round.append(list(outcomes.values()).count("accepted"))
            print(
                f"    A: {outcomes['A']:8}  B: {outcomes['B']:8}  ->  "
                f"stored A = {valves['ValveA']}, B = {valves['ValveB']}"
            )

            set_valve("A", "closed")
            set_valve("B", "closed")

        print(
            f"\n    In {accepted_per_round.count(1)} of {ROUNDS} rounds exactly one "
            "write was accepted; the stored state never had both valves open."
        )


if __name__ == "__main__":
    main()

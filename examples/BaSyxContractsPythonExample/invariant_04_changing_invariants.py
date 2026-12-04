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
Add and relax the invariants of an existing submodel.

The invariants are qualifiers of the submodel, so changing them is a write of the
submodel's metadata -- and that write is checked like any other: a new invariant
must hold on the current state, otherwise it is not stored. A PATCH of the
metadata replaces the invariants with the ones it carries; it can not remove all
of them, since a PATCH without qualifiers leaves them unchanged.

The submodel ``CoolingCircuit`` of a machine tool holds the coolant temperature.

We also try invariants that are defective: they are refused with 400
``SMREPO-CONTRACT-INVALID``.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def main() -> None:
    server = common.connect()
    submodel_id = common.unique_id("CoolingCircuit")

    def set_invariant(expression: dict):
        """Replace the invariants of the submodel with the one :paramref:`expression`."""
        return lambda: submodel_repository.patch_submodel_by_id_metadata(
            server,
            submodel_id,
            aas_types.SubmodelMetadata(
                id=submodel_id,
                id_short="CoolingCircuit",
                qualifiers=[
                    aas_types.Qualifier(
                        type="Inv_CoolingCircuit",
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
                        value=json.dumps(expression),
                    )
                ],
            ),
        )

    def set_temperature(celsius: str):
        return lambda: submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            "Coolant.TemperatureCelsius",
            aas_types.Property(
                id_short="TemperatureCelsius",
                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                value=celsius,
            ),
        )

    with common.temporary_submodel(server, submodel_id):
        submodel_repository.post_submodel(
            server,
            aas_types.Submodel(
                id=submodel_id,
                id_short="CoolingCircuit",
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Coolant",
                        value=[
                            aas_types.Property(
                                id_short="TemperatureCelsius",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value="28",
                            )
                        ],
                    ),
                ],
            ),
        )
        common.heading(f"Created {submodel_id} without invariants: temperature = 28 °C")

        common.attempt(
            "Write temperature = 45: valid, there are no invariants yet",
            set_temperature("45"),
        )

        common.heading("Add an invariant")
        below_40 = {
            "$lt": [
                {"$field": "$sme.Coolant.TemperatureCelsius#value"},
                {"$numVal": 40},
            ]
        }
        common.attempt(
            "Add 'temperature < 40': refused, the current state (45) violates it",
            set_invariant(below_40),
        )
        common.attempt("Write temperature = 30", set_temperature("30"))
        common.attempt("Add 'temperature < 40': valid now", set_invariant(below_40))
        common.attempt(
            "Write temperature = 41: refused by the new invariant",
            set_temperature("41"),
        )

        common.heading("Relax the invariant")
        common.attempt(
            "Replace it with 'temperature < 60'",
            set_invariant(
                {
                    "$lt": [
                        {"$field": "$sme.Coolant.TemperatureCelsius#value"},
                        {"$numVal": 60},
                    ]
                }
            ),
        )
        common.attempt("Write temperature = 41: valid now", set_temperature("41"))

        common.heading("Defective invariants")
        common.attempt(
            "An invariant over operation variables ($ov): there is no invocation",
            set_invariant({"$lt": [{"$field": "$ov.x#value"}, {"$numVal": 1}]}),
        )
        common.attempt(
            "An invariant over the old state ($old.): an invariant is about one state",
            set_invariant(
                {
                    "$ge": [
                        {"$field": "$old.$sme.Coolant.TemperatureCelsius#value"},
                        {"$numVal": 0},
                    ]
                }
            ),
        )
        common.attempt(
            "An invariant over the shell ($aas): writes of the shell would not check it",
            set_invariant(
                {"$eq": [{"$field": "$aas#idShort"}, {"$strVal": "Machine"}]}
            ),
        )
        common.attempt(
            "An invariant on an element instead of the submodel",
            lambda: submodel_repository.post_submodel_element(
                server,
                submodel_id,
                aas_types.Property(
                    id_short="FlowLitersPerMinute",
                    value_type=aas_types.DataTypeDefXSD.DOUBLE,
                    value="12",
                    qualifiers=[
                        aas_types.Qualifier(
                            type="Inv_TemperatureBelow40",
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
                            value=json.dumps(below_40),
                        )
                    ],
                ),
            ),
        )


if __name__ == "__main__":
    main()

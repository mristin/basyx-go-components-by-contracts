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
State that no batch of a production line is ever lost.

The submodel ``BatchTracking`` holds one property per batch (ID-short = batch ID,
value = status, semantic ID = batch). Its invariant says that *no* batch has the
status ``lost``.

The query language quantifies existentially: a comparison over many elements holds
if *some* element satisfies it. A statement about *every* element is therefore
written as the negation of an existential one:

    $not $match(semanticId = Batch, value = "lost")

``$match`` makes both conditions hold for the same element: without it, the
invariant would also be false if some batch existed and some other property had
the value ``lost``.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def batch(batch_id: str, status: str) -> aas_types.Property:
    return aas_types.Property(
        id_short=batch_id,
        value_type=aas_types.DataTypeDefXSD.STRING,
        value=status,
        semantic_id=aas_types.Reference(
            type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
            keys=[
                aas_types.Key(
                    type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                    value="urn:example:concept:Batch",
                )
            ],
        ),
    )


def main() -> None:
    server = common.connect()
    submodel_id = common.unique_id("BatchTracking")

    def set_value(id_short_path: str, value: str):
        return lambda: submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            id_short_path,
            aas_types.Property(
                id_short=id_short_path.split(".")[-1],
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=value,
            ),
        )

    with common.temporary_submodel(server, submodel_id):
        submodel_repository.post_submodel(
            server,
            aas_types.Submodel(
                id=submodel_id,
                id_short="BatchTracking",
                qualifiers=[
                    aas_types.Qualifier(
                        type="Inv_NoBatchLost",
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
                                "$not": {
                                    "$match": [
                                        {
                                            "$eq": [
                                                {
                                                    "$field": "$sme#semanticId.keys[0].value"
                                                },
                                                {
                                                    "$strVal": "urn:example:concept:Batch"
                                                },
                                            ]
                                        },
                                        {
                                            "$eq": [
                                                {"$field": "$sme#value"},
                                                {"$strVal": "lost"},
                                            ]
                                        },
                                    ]
                                }
                            }
                        ),
                    )
                ],
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Batches",
                        value=[batch("B17", "ready"), batch("B18", "inProduction")],
                    ),
                    aas_types.Property(
                        id_short="LastIncident",
                        value_type=aas_types.DataTypeDefXSD.STRING,
                        value="none",
                    ),
                ],
            ),
        )
        common.heading(f"Created {submodel_id}: B17 = ready, B18 = inProduction")

        common.attempt(
            "POST a new batch B19 = ready: valid",
            lambda: submodel_repository.post_submodel_element_by_path(
                server, submodel_id, "Batches", batch("B19", "ready")
            ),
        )
        common.attempt(
            "POST a new batch B20 = lost: violates the invariant",
            lambda: submodel_repository.post_submodel_element_by_path(
                server, submodel_id, "Batches", batch("B20", "lost")
            ),
        )
        common.attempt(
            "PATCH B18 = lost: violates the invariant", set_value("Batches.B18", "lost")
        )
        common.attempt(
            "PATCH LastIncident = lost: valid, LastIncident is not a batch ($match)",
            set_value("LastIncident", "lost"),
        )
        common.attempt(
            "PUT B18 as a batch with status scrapped: valid",
            lambda: submodel_repository.put_submodel_element_by_path(
                server, submodel_id, "Batches.B18", batch("B18", "scrapped")
            ),
        )

        batches = submodel_repository.get_submodel_element_by_path_value_only(
            server, submodel_id, "Batches"
        )
        print(f"\n    Batches = {batches}")


if __name__ == "__main__":
    main()

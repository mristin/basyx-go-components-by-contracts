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
Write operations whose contracts are defective.

The server validates the contracts when an operation is written, not only when it
is invoked. A defective contract is refused with 400 ``SMREPO-CONTRACT-INVALID``,
and the operation is not stored.

A contract that is valid but that this server can not evaluate correctly yet is
refused with 500 ``SMREPO-CONTRACT-UNSUPPORTED``: the request is fine, the server
has a limitation.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("ConveyorBelt")
    url = delegate.implement("SetBeltSpeed", lambda received: common.completed())

    def post_set_belt_speed(*contracts: aas_types.Qualifier):
        """Post the operation ``SetBeltSpeed`` with the given contracts."""
        return lambda: submodel_repository.post_submodel_element(
            server,
            submodel_id,
            aas_types.Operation(
                id_short="SetBeltSpeed",
                input_variables=[
                    aas_types.OperationVariable(
                        value=aas_types.Property(
                            id_short="metersPerSecond",
                            value_type=aas_types.DataTypeDefXSD.DOUBLE,
                        )
                    )
                ],
                qualifiers=[
                    aas_types.Qualifier(
                        type="invocationDelegation",
                        value_type=aas_types.DataTypeDefXSD.STRING,
                        value=url,
                    ),
                    *contracts,
                ],
            ),
        )

    def speed_positive(qualifier_type: str) -> aas_types.Qualifier:
        """Make the precondition 'metersPerSecond > 0' with the given type."""
        return aas_types.Qualifier(
            type=qualifier_type,
            value_type=aas_types.DataTypeDefXSD.STRING,
            kind=aas_types.QualifierKind.VALUE_QUALIFIER,
            semantic_id=aas_types.Reference(
                type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                keys=[
                    aas_types.Key(
                        type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                        value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                    )
                ],
            ),
            value=json.dumps(
                {"$gt": [{"$field": "$ov.metersPerSecond#value"}, {"$numVal": 0}]}
            ),
        )

    with common.temporary_submodel(server, submodel_id):
        submodel_repository.post_submodel(
            server,
            aas_types.Submodel(
                id=submodel_id,
                id_short="ConveyorBelt",
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Belt",
                        value=[
                            aas_types.Property(
                                id_short="MaxSpeed",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value="2.5",
                            ),
                            aas_types.Property(
                                id_short="Speed",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value="0",
                            ),
                        ],
                    ),
                ],
            ),
        )
        common.heading(f"Created {submodel_id}")

        common.attempt(
            "A precondition that reads $old. (there is no 'old' state before the call)",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Pre_NotSlowerThanBefore",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                            )
                        ],
                    ),
                    value=json.dumps(
                        {
                            "$ge": [
                                {"$field": "$ov.metersPerSecond#value"},
                                {"$field": "$old.$sme.Belt.Speed#value"},
                            ]
                        }
                    ),
                )
            ),
        )
        common.attempt(
            "A precondition over an argument that the operation does not have",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Pre_SpeedPositive",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                            )
                        ],
                    ),
                    value=json.dumps(
                        {"$gt": [{"$field": "$ov.speed#value"}, {"$numVal": 0}]}
                    ),
                )
            ),
        )
        common.attempt(
            "A precondition over concept descriptions ($cd), which no invocation has",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Pre_ConceptDescription",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                            )
                        ],
                    ),
                    value=json.dumps({"$eq": [{"$field": "$cd#id"}, {"$strVal": "x"}]}),
                )
            ),
        )
        common.attempt(
            "A precondition that is not valid JSON",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Pre_MetersPerSecondPositive",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                            )
                        ],
                    ),
                    value='{"$gt": [ {"$field": "$ov.metersPerSecond#value"}, ',
                )
            ),
        )
        common.attempt(
            "A precondition qualifier with valueType xs:int",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Pre_MetersPerSecondPositive",
                    value_type=aas_types.DataTypeDefXSD.INT,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                            )
                        ],
                    ),
                    value=json.dumps(
                        {
                            "$gt": [
                                {"$field": "$ov.metersPerSecond#value"},
                                {"$numVal": 0},
                            ]
                        }
                    ),
                )
            ),
        )
        common.attempt(
            "A precondition whose type does not start with 'Pre_'",
            post_set_belt_speed(speed_positive("Precondition")),
        )
        common.attempt(
            "Two preconditions with the same type (it names the contract)",
            post_set_belt_speed(
                speed_positive("Pre_SpeedPositive"),
                speed_positive("Pre_SpeedPositive"),
            ),
        )
        common.attempt(
            "Valid, but unsupported: a $match over two different elements",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Pre_BeltStoppedWithMaximum",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                            )
                        ],
                    ),
                    value=json.dumps(
                        {
                            "$match": [
                                {
                                    "$gt": [
                                        {"$field": "$sme.Belt.MaxSpeed#value"},
                                        {"$numVal": 0},
                                    ]
                                },
                                {
                                    "$eq": [
                                        {"$field": "$sme.Belt.Speed#value"},
                                        {"$numVal": 0},
                                    ]
                                },
                            ]
                        }
                    ),
                )
            ),
        )
        common.attempt(
            "Valid, but unsupported: a comparison of two stored values",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Post_SpeedWithinMaximum",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Postcondition/1/0",
                            )
                        ],
                    ),
                    value=json.dumps(
                        {
                            "$le": [
                                {"$field": "$sme.Belt.Speed#value"},
                                {"$field": "$sme.Belt.MaxSpeed#value"},
                            ]
                        }
                    ),
                )
            ),
        )

        common.attempt(
            "And finally a correct operation",
            post_set_belt_speed(
                aas_types.Qualifier(
                    type="Pre_SpeedWithinMaximum",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    kind=aas_types.QualifierKind.VALUE_QUALIFIER,
                    semantic_id=aas_types.Reference(
                        type=aas_types.ReferenceTypes.EXTERNAL_REFERENCE,
                        keys=[
                            aas_types.Key(
                                type=aas_types.KeyTypes.GLOBAL_REFERENCE,
                                value="https://eclipse.dev/basyx/contracts/Precondition/1/0",
                            )
                        ],
                    ),
                    value=json.dumps(
                        {
                            "$le": [
                                {"$field": "$ov.metersPerSecond#value"},
                                {"$field": "$sme.Belt.MaxSpeed#value"},
                            ]
                        }
                    ),
                )
            ),
        )

    delegate.close()


if __name__ == "__main__":
    main()

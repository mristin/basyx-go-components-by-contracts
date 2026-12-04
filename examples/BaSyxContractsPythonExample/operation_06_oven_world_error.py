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
Tell a contract violation from a failure in the physical world.

The submodel ``IndustrialOven`` offers ``HeatOven(targetCelsius)``.

* Precondition: ``targetCelsius <= Oven.MaxCelsius``.
* Postcondition: ``Oven.Setpoint == targetCelsius``.

The oven can not heat while its door is open. A *correct* implementation then
writes no setpoint and reports ``success: false``. That is not a bug, so it is
not a postcondition violation: postconditions are only checked when the delegate
reports success, and the failed result is passed to the caller unchanged.

A buggy implementation, in contrast, reports success without writing the setpoint.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("IndustrialOven")
    door = {"open": False}

    def heat_oven(received):
        if door["open"]:
            return common.failed("Door is open; heating interlocked")
        if not delegate.buggy:
            submodel_repository.patch_submodel_element_by_path_value_only(
                server,
                submodel_id,
                "Oven.Setpoint",
                aas_types.Property(
                    id_short="Setpoint",
                    value_type=aas_types.DataTypeDefXSD.DOUBLE,
                    value=str(common.number(received["targetCelsius"])),
                ),
            )
        return common.completed()

    heat_oven_operation = aas_types.Operation(
        id_short="HeatOven",
        input_variables=[
            aas_types.OperationVariable(
                value=aas_types.Property(
                    id_short="targetCelsius",
                    value_type=aas_types.DataTypeDefXSD.DOUBLE,
                )
            )
        ],
        qualifiers=[
            aas_types.Qualifier(
                type="invocationDelegation",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=delegate.implement("HeatOven", heat_oven),
            ),
            aas_types.Qualifier(
                type="Pre_TargetWithinMaximum",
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
                            {"$field": "$ov.targetCelsius#value"},
                            {"$field": "$sme.Oven.MaxCelsius#value"},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_SetpointStored",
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
                        "$eq": [
                            {"$field": "$sme.Oven.Setpoint#value"},
                            {"$field": "$ov.targetCelsius#value"},
                        ]
                    }
                ),
            ),
        ],
    )

    with common.temporary_submodel(server, submodel_id):
        submodel_repository.post_submodel(
            server,
            aas_types.Submodel(
                id=submodel_id,
                id_short="IndustrialOven",
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Oven",
                        value=[
                            aas_types.Property(
                                id_short="MaxCelsius",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value="250",
                            ),
                            aas_types.Property(
                                id_short="Setpoint",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value="0",
                            ),
                        ],
                    ),
                    heat_oven_operation,
                ],
            ),
        )
        common.heading(f"Created {submodel_id}: Oven.MaxCelsius = 250")

        def call(target: str):
            return lambda: common.invoke(
                server,
                submodel_id,
                "HeatOven",
                inputs=[
                    aas_types.Property(
                        id_short="targetCelsius",
                        value_type=aas_types.DataTypeDefXSD.DOUBLE,
                        value=target,
                    )
                ],
            )

        common.attempt("HeatOven(180): valid", call("180"))
        common.attempt("HeatOven(300): violates the precondition", call("300"))

        common.heading("Open the oven door (a world error, not a bug)")
        door["open"] = True
        common.attempt(
            "HeatOven(200): the failed result is passed through, "
            "no postcondition is checked",
            call("200"),
        )

        common.heading(
            "Close the door and switch to a buggy implementation (writes no setpoint)"
        )
        door["open"] = False
        delegate.buggy = True
        common.attempt(
            "HeatOven(200): reports success, but the setpoint is unchanged",
            call("200"),
        )

    delegate.close()


if __name__ == "__main__":
    main()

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
Command the target speed of a spindle drive.

The submodel ``SpindleDrive`` of a milling machine offers ``SetTargetSpeed(rpm)``.

* Preconditions: ``rpm >= 0`` and ``rpm <= Limits.MaxRpm`` (read from the submodel).
* Postcondition: the stored *command* ``Drive.TargetRpm`` equals ``rpm``.
  It is not about whether the spindle physically reached that speed -- that is
  a world error, which the operation reports in its result (see operation_06).

We call the operation with a valid speed, with a negative one, with one above
the limit, and finally switch the delegate to a buggy implementation which
stores the speed in revolutions per *second* (a unit mix-up).
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("SpindleDrive")

    def set_target_speed(received):
        rpm = common.number(received["rpm"])
        stored = rpm / 60.0 if delegate.buggy else rpm
        submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            "Drive.TargetRpm",
            aas_types.Property(
                id_short="TargetRpm",
                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                value=str(stored),
            ),
        )
        return common.completed()

    set_target_speed_operation = aas_types.Operation(
        id_short="SetTargetSpeed",
        input_variables=[
            aas_types.OperationVariable(
                value=aas_types.Property(
                    id_short="rpm", value_type=aas_types.DataTypeDefXSD.DOUBLE
                )
            )
        ],
        qualifiers=[
            aas_types.Qualifier(
                type="invocationDelegation",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=delegate.implement("SetTargetSpeed", set_target_speed),
            ),
            aas_types.Qualifier(
                type="Pre_RpmNotNegative",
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
                    {"$ge": [{"$field": "$ov.rpm#value"}, {"$numVal": 0}]}
                ),
            ),
            aas_types.Qualifier(
                type="Pre_RpmWithinLimit",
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
                            {"$field": "$ov.rpm#value"},
                            {"$field": "$sme.Limits.MaxRpm#value"},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_TargetRpmStored",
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
                            {"$field": "$sme.Drive.TargetRpm#value"},
                            {"$field": "$ov.rpm#value"},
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
                id_short="SpindleDrive",
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Limits",
                        value=[
                            aas_types.Property(
                                id_short="MaxRpm",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value="3000",
                            )
                        ],
                    ),
                    aas_types.SubmodelElementCollection(
                        id_short="Drive",
                        value=[
                            aas_types.Property(
                                id_short="TargetRpm",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value="0",
                            )
                        ],
                    ),
                    set_target_speed_operation,
                ],
            ),
        )
        common.heading(f"Created {submodel_id} with Limits.MaxRpm = 3000")

        def call(rpm: str):
            return lambda: common.invoke(
                server,
                submodel_id,
                "SetTargetSpeed",
                inputs=[
                    aas_types.Property(
                        id_short="rpm",
                        value_type=aas_types.DataTypeDefXSD.DOUBLE,
                        value=rpm,
                    )
                ],
            )

        def target_rpm():
            return submodel_repository.get_submodel_element_by_path_value_only(
                server, submodel_id, "Drive.TargetRpm"
            )

        common.attempt("SetTargetSpeed(1500): valid", call("1500"))
        print(f"    Drive.TargetRpm is now {target_rpm()}")

        calls_before = delegate.calls
        common.attempt(
            "SetTargetSpeed(-1): violates Pre_RpmNotNegative", call("-1")
        )
        common.attempt(
            "SetTargetSpeed(3000.5): violates Pre_RpmWithinLimit",
            call("3000.5"),
        )
        print(
            f"    The delegate was called {delegate.calls - calls_before} times "
            "for these two."
        )

        common.heading(
            "Switch the delegate to a buggy implementation (stores rpm / 60)"
        )
        delegate.buggy = True
        common.attempt(
            "SetTargetSpeed(1200): the delegate runs, but the postcondition catches the bug",
            call("1200"),
        )
        print(
            f"    Drive.TargetRpm is now {target_rpm()} "
            "(the delegate's write went through; the contract only reports the bug)"
        )

    delegate.close()


if __name__ == "__main__":
    main()

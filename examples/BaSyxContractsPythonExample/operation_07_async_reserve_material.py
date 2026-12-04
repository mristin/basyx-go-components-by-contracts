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
Invoke an operation asynchronously.

Same warehouse as in ``operation_02``, but the reservation takes a while (it
waits for a confirmation of the warehouse management system), so we invoke it
with ``/invoke-async`` and poll its status.

* Preconditions are checked *before* the server accepts the call: a violation is
  answered with 400 at once, and no job is created.
* Postconditions are checked when the delegate is done; a violation makes the job
  ``Failed``, with the violated contract in the messages of its result.
* The postconditions use ``$old.``; for an asynchronous call, the server stores
  this snapshot in the database while the job runs, and deletes it afterwards.
"""

import json
import time

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("MaterialStock")

    def reserve_material(received):
        time.sleep(1.5)
        quantity = int(common.number(received["quantity"]))
        available = int(
            submodel_repository.get_submodel_element_by_path_value_only(
                server, submodel_id, "Inventory.Available"
            )
        )
        reserved = int(
            submodel_repository.get_submodel_element_by_path_value_only(
                server, submodel_id, "Inventory.Reserved"
            )
        )
        submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            "Inventory.Available",
            aas_types.Property(
                id_short="Available",
                value_type=aas_types.DataTypeDefXSD.INT,
                value=str(available - quantity),
            ),
        )
        submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            "Inventory.Reserved",
            aas_types.Property(
                id_short="Reserved",
                value_type=aas_types.DataTypeDefXSD.INT,
                value=str(
                    reserved - quantity if delegate.buggy else reserved + quantity
                ),
            ),
        )
        return common.completed()

    reserve_material_operation = aas_types.Operation(
        id_short="ReserveMaterial",
        input_variables=[
            aas_types.OperationVariable(
                value=aas_types.Property(
                    id_short="quantity", value_type=aas_types.DataTypeDefXSD.INT
                )
            )
        ],
        qualifiers=[
            aas_types.Qualifier(
                type="invocationDelegation",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=delegate.implement("ReserveMaterial", reserve_material),
            ),
            aas_types.Qualifier(
                type="Pre_QuantityPositive",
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
                    {"$gt": [{"$field": "$ov.quantity#value"}, {"$numVal": 0}]}
                ),
            ),
            aas_types.Qualifier(
                type="Pre_QuantityAvailable",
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
                            {"$field": "$ov.quantity#value"},
                            {"$field": "$sme.Inventory.Available#value"},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_ReservedNotDecreased",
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
                        "$ge": [
                            {"$field": "$sme.Inventory.Reserved#value"},
                            {"$field": "$old.$sme.Inventory.Reserved#value"},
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
                id_short="MaterialStock",
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Inventory",
                        value=[
                            aas_types.Property(
                                id_short="Available",
                                value_type=aas_types.DataTypeDefXSD.INT,
                                value="120",
                            ),
                            aas_types.Property(
                                id_short="Reserved",
                                value_type=aas_types.DataTypeDefXSD.INT,
                                value="30",
                            ),
                        ],
                    ),
                    reserve_material_operation,
                ],
            ),
        )
        common.heading(f"Created {submodel_id}: Available = 120, Reserved = 30")

        def call_async(quantity: str):
            def run():
                handle = submodel_repository.invoke_operation_async(
                    server,
                    submodel_id,
                    "ReserveMaterial",
                    aas_types.OperationRequestAsync(
                        client_timeout_duration="PT30S",
                        input_arguments=[
                            aas_types.OperationVariable(
                                value=aas_types.Property(
                                    id_short="quantity",
                                    value_type=aas_types.DataTypeDefXSD.INT,
                                    value=quantity,
                                )
                            )
                        ],
                    ),
                )
                print(f"    202 Accepted, handle {handle.handle_id}")
                return common.wait_for_async_result(
                    server, submodel_id, "ReserveMaterial", handle
                )

            return run

        common.attempt("ReserveMaterial(20), async: valid", call_async("20"))
        common.attempt(
            "ReserveMaterial(1000), async: refused at once, no job is created",
            call_async("1000"),
        )

        common.heading(
            "Switch the delegate to a buggy implementation (decreases Reserved)"
        )
        delegate.buggy = True
        common.attempt(
            "ReserveMaterial(5), async: accepted, but the job fails on the postcondition",
            call_async("5"),
        )

    delegate.close()


if __name__ == "__main__":
    main()

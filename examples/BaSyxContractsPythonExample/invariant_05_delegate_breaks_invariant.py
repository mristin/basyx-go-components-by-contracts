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
Let the invariants protect the state from an operation that forgot a precondition.

The submodel ``FinishedGoods`` holds the stock of finished goods with the
invariant ``Stock.OnHand >= 0``, and offers ``ShipOrder(quantity)``. The modeller
forgot the precondition ``quantity <= Stock.OnHand``.

The delegate (the shipping system) writes the new stock through the API like any
other client, so its write is checked against the invariant. Shipping more than is
on hand makes that write fail with 400; a correct delegate then reports a failed
result, and the stock is unchanged.

Finally, we add the missing precondition: the call is refused with 400 *before*
the delegate runs, which is where the error belongs.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import errors, submodel_repository

import common


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("FinishedGoods")

    def ship_order(received):
        quantity = int(common.number(received["quantity"]))
        on_hand = int(
            submodel_repository.get_submodel_element_by_path_value_only(
                server, submodel_id, "Stock.OnHand"
            )
        )
        try:
            submodel_repository.patch_submodel_element_by_path_value_only(
                server,
                submodel_id,
                "Stock.OnHand",
                aas_types.Property(
                    id_short="OnHand",
                    value_type=aas_types.DataTypeDefXSD.INT,
                    value=str(on_hand - quantity),
                ),
            )
        except errors.BadRequest as error:
            return common.failed(f"Could not book the shipment: {error}")
        return common.completed()

    url = delegate.implement("ShipOrder", ship_order)

    quantity_positive = aas_types.Qualifier(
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
        value=json.dumps({"$gt": [{"$field": "$ov.quantity#value"}, {"$numVal": 0}]}),
    )

    def ship_order_operation(
        *preconditions: aas_types.Qualifier,
    ) -> aas_types.Operation:
        return aas_types.Operation(
            id_short="ShipOrder",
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
                    value=url,
                ),
                *preconditions,
            ],
        )

    def call(quantity: str):
        return lambda: common.invoke(
            server,
            submodel_id,
            "ShipOrder",
            inputs=[
                aas_types.Property(
                    id_short="quantity",
                    value_type=aas_types.DataTypeDefXSD.INT,
                    value=quantity,
                )
            ],
        )

    with common.temporary_submodel(server, submodel_id):
        submodel_repository.post_submodel(
            server,
            aas_types.Submodel(
                id=submodel_id,
                id_short="FinishedGoods",
                qualifiers=[
                    aas_types.Qualifier(
                        type="Inv_OnHandNotNegative",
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
                                "$ge": [
                                    {"$field": "$sme.Stock.OnHand#value"},
                                    {"$numVal": 0},
                                ]
                            }
                        ),
                    )
                ],
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Stock",
                        value=[
                            aas_types.Property(
                                id_short="OnHand",
                                value_type=aas_types.DataTypeDefXSD.INT,
                                value="50",
                            )
                        ],
                    ),
                    ship_order_operation(quantity_positive),
                ],
            ),
        )
        common.heading(
            f"Created {submodel_id}: OnHand = 50, ShipOrder without a stock precondition"
        )

        common.attempt("ShipOrder(20): valid", call("20"))
        common.attempt(
            "ShipOrder(40): the delegate's write is refused by the invariant",
            call("40"),
        )
        on_hand = submodel_repository.get_submodel_element_by_path_value_only(
            server, submodel_id, "Stock.OnHand"
        )
        print(f"    Stock.OnHand = {on_hand}")

        common.heading("Add the missing precondition 'quantity <= Stock.OnHand'")
        submodel_repository.put_submodel_element_by_path(
            server,
            submodel_id,
            "ShipOrder",
            ship_order_operation(
                quantity_positive,
                aas_types.Qualifier(
                    type="Pre_QuantityOnHand",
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
                                {"$field": "$sme.Stock.OnHand#value"},
                            ]
                        }
                    ),
                ),
            ),
        )
        calls_before = delegate.calls
        common.attempt("ShipOrder(40): refused before the delegate runs", call("40"))
        print(f"    The delegate was called {delegate.calls - calls_before} times.")

    delegate.close()


if __name__ == "__main__":
    main()

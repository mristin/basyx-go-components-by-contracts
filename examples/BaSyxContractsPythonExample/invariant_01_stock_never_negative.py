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
Keep the stock levels of a warehouse non-negative, whoever writes them.

The submodel ``MaterialStock`` declares two invariants as qualifiers on the
submodel itself:

1. ``Inventory.Available >= 0``
2. ``Inventory.Reserved >= 0``

Every write of the submodel is checked in its database transaction: the write is
accepted only if all invariants hold on the state *after* it; otherwise it is
rolled back and refused with 400 ``SMREPO-INVARIANT-VIOLATED``. This includes the
creation of the submodel. Reads check nothing.

We try the different write endpoints: POST and PUT of the submodel, PATCH of a
value and DELETE of an element.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import errors, submodel_repository

import common


def material_stock(
    submodel_id: str, available: str, reserved: str
) -> aas_types.Submodel:
    return aas_types.Submodel(
        id=submodel_id,
        id_short="MaterialStock",
        qualifiers=[
            aas_types.Qualifier(
                type="Inv_AvailableNotNegative",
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
                            {"$field": "$sme.Inventory.Available#value"},
                            {"$numVal": 0},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Inv_ReservedNotNegative",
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
                            {"$field": "$sme.Inventory.Reserved#value"},
                            {"$numVal": 0},
                        ]
                    }
                ),
            ),
        ],
        submodel_elements=[
            aas_types.SubmodelElementCollection(
                id_short="Inventory",
                value=[
                    aas_types.Property(
                        id_short="Available",
                        value_type=aas_types.DataTypeDefXSD.INT,
                        value=available,
                    ),
                    aas_types.Property(
                        id_short="Reserved",
                        value_type=aas_types.DataTypeDefXSD.INT,
                        value=reserved,
                    ),
                ],
            )
        ],
    )


def main() -> None:
    server = common.connect()
    submodel_id = common.unique_id("MaterialStock")

    def show_state() -> None:
        try:
            inventory = submodel_repository.get_submodel_element_by_path_value_only(
                server, submodel_id, "Inventory"
            )
            print(f"    state: {inventory}")
        except errors.NotFound:
            print("    state: not found")

    def set_inventory(id_short: str, value: str):
        return lambda: submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            f"Inventory.{id_short}",
            aas_types.Property(
                id_short=id_short,
                value_type=aas_types.DataTypeDefXSD.INT,
                value=value,
            ),
        )

    with common.temporary_submodel(server, submodel_id):
        common.heading("Creating a submodel is a write, too")
        common.attempt(
            "POST with Reserved = -1: violates Inv_ReservedNotNegative",
            lambda: submodel_repository.post_submodel(
                server, material_stock(submodel_id, "120", "-1")
            ),
        )
        common.attempt(
            "GET: the submodel does not exist",
            lambda: submodel_repository.get_submodel_by_id(server, submodel_id),
        )
        common.attempt(
            "POST with Available = -5, Reserved = -1: both violations are reported",
            lambda: submodel_repository.post_submodel(
                server, material_stock(submodel_id, "-5", "-1")
            ),
        )
        common.attempt(
            "POST with Available = 120, Reserved = 30: valid",
            lambda: submodel_repository.post_submodel(
                server, material_stock(submodel_id, "120", "30")
            ),
        )

        common.heading("Writes of values")
        common.attempt(
            "PATCH Inventory.Reserved = 45: valid", set_inventory("Reserved", "45")
        )
        common.attempt(
            "PATCH Inventory.Available = -10: violates Inv_AvailableNotNegative",
            set_inventory("Available", "-10"),
        )
        show_state()

        common.heading("Replacing the whole submodel")
        common.attempt(
            "PUT with Reserved = -3: violates Inv_ReservedNotNegative",
            lambda: submodel_repository.put_submodel_by_id(
                server, submodel_id, material_stock(submodel_id, "100", "-3")
            ),
        )
        common.attempt(
            "PUT with Available = 100, Reserved = 0: valid",
            lambda: submodel_repository.put_submodel_by_id(
                server, submodel_id, material_stock(submodel_id, "100", "0")
            ),
        )
        show_state()

        common.heading("Deleting an element")
        common.attempt(
            "DELETE Inventory.Reserved: a missing value is the empty set, "
            "so 'Reserved >= 0' is false",
            lambda: submodel_repository.delete_submodel_element_by_path(
                server, submodel_id, "Inventory.Reserved"
            ),
        )
        show_state()

        common.heading("Deleting the whole submodel checks nothing")
        common.attempt(
            "DELETE the submodel",
            lambda: submodel_repository.delete_submodel_by_id(server, submodel_id),
        )


if __name__ == "__main__":
    main()

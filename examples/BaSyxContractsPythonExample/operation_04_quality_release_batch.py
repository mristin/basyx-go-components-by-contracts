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
Release a production batch after the quality inspection.

The submodel ``BatchTracking`` holds one property per batch in the collection
``Batches``: its ID-short is the batch ID, its value the status (``ready``,
``inProduction``, ``released``), and its semantic ID marks it as a batch.
``ReleaseBatch(batchId)`` releases one batch.

``$match`` requires all its conditions to hold for the *same* element, so we can
say "the batch with this ID is ready" instead of "some batch has this ID and some
batch is ready":

* Precondition: ``$match(semanticId = Batch, idShort = batchId, value = "ready")``.
* Postconditions:

  * the same ``$match`` over ``$old.$sme``: the batch was ready at the time of the call,
  * the same ``$match`` with ``released``: it is released now.

A postcondition "no *other* batch changed" would need to correlate the old and
the new state of the same batch, which the query language can not express.

The buggy delegate releases the wrong batch: a batch that is still in production.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("BatchTracking")

    def release_batch(received):
        batch_id = common.text(received["batchId"])
        target = "B18" if delegate.buggy else batch_id
        submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            f"Batches.{target}",
            aas_types.Property(
                id_short=target,
                value_type=aas_types.DataTypeDefXSD.STRING,
                value="released",
            ),
        )
        return common.completed()

    release_batch_operation = aas_types.Operation(
        id_short="ReleaseBatch",
        input_variables=[
            aas_types.OperationVariable(
                value=aas_types.Property(
                    id_short="batchId", value_type=aas_types.DataTypeDefXSD.STRING
                )
            )
        ],
        qualifiers=[
            aas_types.Qualifier(
                type="invocationDelegation",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=delegate.implement("ReleaseBatch", release_batch),
            ),
            aas_types.Qualifier(
                type="Pre_BatchReady",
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
                                "$eq": [
                                    {"$field": "$sme#semanticId.keys[0].value"},
                                    {"$strVal": "urn:example:concept:Batch"},
                                ]
                            },
                            {
                                "$eq": [
                                    {"$field": "$sme#idShort"},
                                    {"$field": "$ov.batchId#value"},
                                ]
                            },
                            {"$eq": [{"$field": "$sme#value"}, {"$strVal": "ready"}]},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_BatchWasReady",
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
                        "$match": [
                            {
                                "$eq": [
                                    {"$field": "$old.$sme#semanticId.keys[0].value"},
                                    {"$strVal": "urn:example:concept:Batch"},
                                ]
                            },
                            {
                                "$eq": [
                                    {"$field": "$old.$sme#idShort"},
                                    {"$field": "$ov.batchId#value"},
                                ]
                            },
                            {
                                "$eq": [
                                    {"$field": "$old.$sme#value"},
                                    {"$strVal": "ready"},
                                ]
                            },
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_BatchReleased",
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
                        "$match": [
                            {
                                "$eq": [
                                    {"$field": "$sme#semanticId.keys[0].value"},
                                    {"$strVal": "urn:example:concept:Batch"},
                                ]
                            },
                            {
                                "$eq": [
                                    {"$field": "$sme#idShort"},
                                    {"$field": "$ov.batchId#value"},
                                ]
                            },
                            {
                                "$eq": [
                                    {"$field": "$sme#value"},
                                    {"$strVal": "released"},
                                ]
                            },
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
                id_short="BatchTracking",
                submodel_elements=[
                    aas_types.SubmodelElementCollection(
                        id_short="Batches",
                        value=[
                            aas_types.Property(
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
                            for batch_id, status in (
                                ("B17", "ready"),
                                ("B18", "inProduction"),
                                ("B19", "ready"),
                            )
                        ],
                    ),
                    release_batch_operation,
                ],
            ),
        )
        common.heading(
            f"Created {submodel_id}: B17 = ready, B18 = inProduction, B19 = ready"
        )

        def call(batch_id: str):
            return lambda: common.invoke(
                server,
                submodel_id,
                "ReleaseBatch",
                inputs=[
                    aas_types.Property(
                        id_short="batchId",
                        value_type=aas_types.DataTypeDefXSD.STRING,
                        value=batch_id,
                    )
                ],
            )

        common.attempt("ReleaseBatch(B17): valid", call("B17"))
        common.attempt(
            "ReleaseBatch(B18): B18 exists and some batch is ready, but not the same one",
            call("B18"),
        )
        common.attempt("ReleaseBatch(B99): there is no such batch", call("B99"))
        common.attempt("ReleaseBatch(B17) again: it is already released", call("B17"))

        common.heading(
            "Switch the delegate to a buggy implementation (releases B18 instead)"
        )
        delegate.buggy = True
        common.attempt("ReleaseBatch(B19): the wrong batch is released", call("B19"))

        for batch_id in ("B17", "B18", "B19"):
            status = submodel_repository.get_submodel_element_by_path_value_only(
                server, submodel_id, f"Batches.{batch_id}"
            )
            print(f"    {batch_id} = {status}")

    delegate.close()


if __name__ == "__main__":
    main()

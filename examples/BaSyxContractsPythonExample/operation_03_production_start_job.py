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
Start a production job on a production cell.

The submodel ``ProductionCell`` lists the products the cell is set up for in the
list ``SupportedProducts`` and offers ``StartJob(productType, quantity) -> jobId``.

* Preconditions:

  * ``productType`` is one of ``SupportedProducts[]`` -- a wildcard over a list,
    which holds if *some* item matches,
  * ``quantity > 0``, and
  * ``quantity <= Capacity.MaxBatchSize``.

* Postconditions:

  * the returned ``jobId`` starts with ``JOB-``, and
  * ``JobState.CurrentProduct`` equals the requested ``productType``.

All violated contracts are reported, not just the first. The buggy delegate
returns a job ID in lower case.
"""

import json

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("ProductionCell")

    def start_job(received):
        product_type = common.text(received["productType"])
        submodel_repository.patch_submodel_element_by_path_value_only(
            server,
            submodel_id,
            "JobState.CurrentProduct",
            aas_types.Property(
                id_short="CurrentProduct",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=product_type,
            ),
        )
        job_id = f"{'job' if delegate.buggy else 'JOB'}-{delegate.calls}"
        return common.completed(
            outputs=[
                aas_types.Property(
                    id_short="jobId",
                    value_type=aas_types.DataTypeDefXSD.STRING,
                    value=job_id,
                )
            ]
        )

    start_job_operation = aas_types.Operation(
        id_short="StartJob",
        input_variables=[
            aas_types.OperationVariable(
                value=aas_types.Property(
                    id_short="productType", value_type=aas_types.DataTypeDefXSD.STRING
                )
            ),
            aas_types.OperationVariable(
                value=aas_types.Property(
                    id_short="quantity", value_type=aas_types.DataTypeDefXSD.INT
                )
            ),
        ],
        output_variables=[
            aas_types.OperationVariable(
                value=aas_types.Property(
                    id_short="jobId", value_type=aas_types.DataTypeDefXSD.STRING
                )
            )
        ],
        qualifiers=[
            aas_types.Qualifier(
                type="invocationDelegation",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=delegate.implement("StartJob", start_job),
            ),
            aas_types.Qualifier(
                type="Pre_ProductSupported",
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
                        "$eq": [
                            {"$field": "$ov.productType#value"},
                            {"$field": "$sme.SupportedProducts[]#value"},
                        ]
                    }
                ),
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
                type="Pre_QuantityWithinBatchSize",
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
                            {"$field": "$sme.Capacity.MaxBatchSize#value"},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_JobIdPrefixed",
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
                        "$starts-with": [
                            {"$field": "$ov.jobId#value"},
                            {"$strVal": "JOB-"},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_CurrentProductStored",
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
                            {"$field": "$sme.JobState.CurrentProduct#value"},
                            {"$field": "$ov.productType#value"},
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
                id_short="ProductionCell",
                submodel_elements=[
                    aas_types.SubmodelElementList(
                        id_short="SupportedProducts",
                        type_value_list_element=aas_types.AASSubmodelElements.PROPERTY,
                        value_type_list_element=aas_types.DataTypeDefXSD.STRING,
                        value=[
                            aas_types.Property(
                                value_type=aas_types.DataTypeDefXSD.STRING,
                                value="GearboxHousing",
                            ),
                            aas_types.Property(
                                value_type=aas_types.DataTypeDefXSD.STRING,
                                value="PumpImpeller",
                            ),
                        ],
                    ),
                    aas_types.SubmodelElementCollection(
                        id_short="Capacity",
                        value=[
                            aas_types.Property(
                                id_short="MaxBatchSize",
                                value_type=aas_types.DataTypeDefXSD.INT,
                                value="500",
                            )
                        ],
                    ),
                    aas_types.SubmodelElementCollection(
                        id_short="JobState",
                        value=[
                            aas_types.Property(
                                id_short="CurrentProduct",
                                value_type=aas_types.DataTypeDefXSD.STRING,
                                value="none",
                            )
                        ],
                    ),
                    start_job_operation,
                ],
            ),
        )
        common.heading(
            f"Created {submodel_id}: SupportedProducts = [GearboxHousing, PumpImpeller], "
            "MaxBatchSize = 500"
        )

        def call(product_type: str, quantity: str):
            return lambda: common.invoke(
                server,
                submodel_id,
                "StartJob",
                inputs=[
                    aas_types.Property(
                        id_short="productType",
                        value_type=aas_types.DataTypeDefXSD.STRING,
                        value=product_type,
                    ),
                    aas_types.Property(
                        id_short="quantity",
                        value_type=aas_types.DataTypeDefXSD.INT,
                        value=quantity,
                    ),
                ],
            )

        common.attempt(
            "StartJob(PumpImpeller, 100): valid", call("PumpImpeller", "100")
        )
        common.attempt(
            "StartJob(TurbineBlade, 10): the cell is not set up for this product",
            call("TurbineBlade", "10"),
        )
        common.attempt(
            "StartJob(GearboxHousing, 501): batch too large",
            call("GearboxHousing", "501"),
        )
        common.attempt(
            "StartJob(TurbineBlade, 0): two preconditions violated, both are reported",
            call("TurbineBlade", "0"),
        )

        common.heading(
            "Switch the delegate to a buggy implementation (returns job-<n>)"
        )
        delegate.buggy = True
        common.attempt(
            "StartJob(GearboxHousing, 50): the output violates Post_JobIdPrefixed; "
            "no output arguments are returned",
            call("GearboxHousing", "50"),
        )

    delegate.close()


if __name__ == "__main__":
    main()

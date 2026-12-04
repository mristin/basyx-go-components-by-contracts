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
Adapt a baking recipe to an oven, with structured arguments.

The submodel ``IndustrialOven`` offers ``AdaptRecipe(recipe)``, where ``recipe``
is an in-output argument: a collection with a multi-language ``title`` and a list
``steps`` of collections, each with a temperature ``temp``.
The contracts navigate into the argument with ``$ov.recipe.steps[].temp#value``,
exactly as ``$sme`` navigates into the stored submodel.

* Preconditions:

  * no step is hotter than ``Oven.MaxCelsius``: written as ``$not`` of "some step
    is hotter", since a field over a list holds if *some* item matches, and
  * the title has an English text.

* Postconditions:

  * the first step was not made cooler: ``$ov.recipe.steps[0].temp`` (what the
    delegate returns) ``>= $old.$ov.recipe.steps[0].temp`` (what we sent), and
  * still no step is hotter than ``Oven.MaxCelsius``.

The correct delegate pre-heats every step by 10 °C, capped at the maximum.
The buggy one lowers the first step.
"""

import json
from typing import List

import aas_core3_2.types as aas_types
from aas_client3_2 import submodel_repository

import common


def recipe(
    *temperatures: float, language: str = "en"
) -> aas_types.SubmodelElementCollection:
    return aas_types.SubmodelElementCollection(
        id_short="recipe",
        value=[
            aas_types.MultiLanguageProperty(
                id_short="title",
                value=[
                    aas_types.LangStringTextType(
                        language=language, text="Sourdough bread"
                    )
                ],
            ),
            aas_types.SubmodelElementList(
                id_short="steps",
                type_value_list_element=(
                    aas_types.AASSubmodelElements.SUBMODEL_ELEMENT_COLLECTION
                ),
                value=[
                    aas_types.SubmodelElementCollection(
                        value=[
                            aas_types.Property(
                                id_short="temp",
                                value_type=aas_types.DataTypeDefXSD.DOUBLE,
                                value=str(temperature),
                            )
                        ]
                    )
                    for temperature in temperatures
                ],
            ),
        ],
    )


def temperatures_of(argument: aas_types.SubmodelElement) -> List[float]:
    steps = next(
        element
        for element in argument.descend_once()
        if isinstance(element, aas_types.SubmodelElementList)
    )
    return [
        common.number(temperature)
        for temperature in steps.descend()
        if isinstance(temperature, aas_types.Property)
    ]


def main() -> None:
    server = common.connect()
    delegate = common.Delegate()
    submodel_id = common.unique_id("IndustrialOven")
    max_celsius = 250.0

    def adapt_recipe(received):
        temperatures = temperatures_of(received["recipe"])
        if delegate.buggy:
            adapted = [temperatures[0] - 20] + temperatures[1:]
        else:
            adapted = [min(t + 10, max_celsius) for t in temperatures]
        return common.completed(inoutputs=[recipe(*adapted)])

    no_step_above_maximum = {
        "$not": {
            "$gt": [
                {"$field": "$ov.recipe.steps[].temp#value"},
                {"$field": "$sme.Oven.MaxCelsius#value"},
            ]
        }
    }

    adapt_recipe_operation = aas_types.Operation(
        id_short="AdaptRecipe",
        inoutput_variables=[aas_types.OperationVariable(value=recipe())],
        qualifiers=[
            aas_types.Qualifier(
                type="invocationDelegation",
                value_type=aas_types.DataTypeDefXSD.STRING,
                value=delegate.implement("AdaptRecipe", adapt_recipe),
            ),
            aas_types.Qualifier(
                type="Pre_NoStepAboveMaximum",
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
                value=json.dumps(no_step_above_maximum),
            ),
            aas_types.Qualifier(
                type="Pre_TitleInEnglish",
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
                            {"$field": "$ov.recipe.title#language"},
                            {"$strVal": "en"},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_FirstStepNotCooler",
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
                            {"$field": "$ov.recipe.steps[0].temp#value"},
                            {"$field": "$old.$ov.recipe.steps[0].temp#value"},
                        ]
                    }
                ),
            ),
            aas_types.Qualifier(
                type="Post_NoStepAboveMaximum",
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
                value=json.dumps(no_step_above_maximum),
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
                                value=str(max_celsius),
                            )
                        ],
                    ),
                    adapt_recipe_operation,
                ],
            ),
        )
        common.heading(f"Created {submodel_id}: Oven.MaxCelsius = {max_celsius}")

        def call(*temperatures: float, language: str = "en"):
            def run():
                result = common.invoke(
                    server,
                    submodel_id,
                    "AdaptRecipe",
                    inoutputs=[recipe(*temperatures, language=language)],
                )
                assert result.inoutput_arguments is not None
                adapted = temperatures_of(result.inoutput_arguments[0].value)
                print(f"    adapted steps: {adapted}")
                return result

            return run

        common.attempt(
            "AdaptRecipe(steps = [180, 220, 245]): valid", call(180, 220, 245)
        )
        common.attempt(
            "AdaptRecipe(steps = [180, 260]): the second step is too hot for the oven",
            call(180, 260),
        )
        common.attempt(
            "AdaptRecipe(title only in German): violates Pre_TitleInEnglish",
            call(180, 200, language="de"),
        )

        common.heading(
            "Switch the delegate to a buggy implementation (lowers the first step)"
        )
        delegate.buggy = True
        common.attempt(
            "AdaptRecipe(steps = [180, 220]): the first step got cooler", call(180, 220)
        )

    delegate.close()


if __name__ == "__main__":
    main()

# Design: Contracts for Submodels and their Operations

Status: **Draft, for review.**
Pre- and postconditions (sections 1–6) and Submodel invariants (section 7) are implemented.

## 1. Goal

The Submodel Repository delegates the invocation of an `Operation` to the endpoint named in its `invocationDelegation` qualifier.
For each invocation we enforce Design-by-Contract style assertions:

* **Preconditions** are checked *before* delegation.
  A violation is the **client's** fault, so the response is `400 Bad Request` and the delegate is not called.
* **Postconditions** are checked *after* a successful delegation.
  A violation is a **logic error of the supplier**, so the response is `500 Internal Server Error`.

The operation's model declares its contracts as `Qualifier`s.
The contracts use the AAS Query Language `LogicalExpression` (Part 2, already implemented in `internal/common/model/grammar`) with two additions:

| Addition | Purpose                                                          |
|----------|------------------------------------------------------------------|
| `$ov`    | Field root that reads the operation variables (the arguments)    |
| `$old.`  | Prefix in postconditions: the value at invocation time ("old")   |

In addition, a Submodel can declare **invariants** (section 7): properties of its state that hold after every write.
The service checks them in the transaction of every write of the Submodel, including its creation, and rejects a write after which an invariant would be false.

### 1.1 What postconditions are for (and what they are not for)

A postcondition states what a **correct implementation** guarantees about its result and about the state change, relative to its inputs and the old state.
If it does not hold, the implementation is buggy.

A postcondition is **not** a check of the physical world.
"The oven temperature is too high" or "the robot did not reach its position" are world errors.
The operation reports them itself, through its normal result (`success: false`, `executionState: Failed`, messages, or output variables).
A correct implementation can still produce them, so they are not contract violations.

Consequently (as in Eiffel, where postconditions apply to normal termination only):

* Postconditions are evaluated **only** when the delegate returns a successful result: HTTP 2xx, `executionState = Completed` and `success = true`.
* Every other outcome (delegate unreachable, non-2xx, `success: false`, `Failed`, `Timeout`) is passed through exactly as it is today, and no postcondition is evaluated.

Good postconditions are relations such as:

* "the commanded setpoint stored in the submodel equals the requested setpoint", not "the drive reached the setpoint";
* "the reserved quantity did not decrease";
* "the returned job id has the prefix `JOB-`";
* "the returned remaining stock does not exceed the old available stock".

## 2. Declaring contracts

### 2.1 Qualifiers

A contract is one `Qualifier` on the `Operation`:

| Qualifier attribute | Precondition                                   | Postcondition                                   |
|---------------------|------------------------------------------------|-------------------------------------------------|
| `semanticId`        | `ExternalReference` → `GlobalReference` key `https://eclipse.dev/basyx/contracts/Precondition/1/0` | … `https://eclipse.dev/basyx/contracts/Postcondition/1/0` |
| `type`              | `Pre_<name>`, unique among the qualifiers of the Operation | `Post_<name>`, likewise                 |
| `valueType`         | `xs:string` (mandatory)                        | `xs:string` (mandatory)                         |
| `value`             | JSON encoding of a `LogicalExpression`         | JSON encoding of a `LogicalExpression`          |
| `kind`              | `ValueQualifier` (recommended, not enforced)   | `ValueQualifier`                                |

`type` is the metamodel attribute `Qualifier/type` of type `QualifierType` (a `NameType`, i.e. a string of at most 128 characters).
It is mandatory but has no XSD data type: `valueType` describes only `value`.

`type` names the contract, like an assertion tag in Eiffel (`positive_quantity: quantity > 0`).
It is the prefix of the contract's kind followed by a name, e.g. `Pre_QuantityPositive` or `Post_ReservedNotDecreased`, and the violation messages quote it (section 5).
Constraint AASd-021 requires the `type`s of all qualifiers of an element to be unique, so an element with several contracts needs one name per contract anyway.
The service enforces both rules for contract qualifiers on write, whatever `server.strictVerification` says (section 2.2): a duplicate name would make a message ambiguous, and the prefix keeps the name consistent with the kind.
An Extension is no alternative: constraint AASd-077 requires its `name` to be unique in the same way, and a contract is a statement about the element it qualifies, as `invocationDelegation` is.

`kind` should be set explicitly to `ValueQualifier`, because the metamodel's default (`ConceptQualifier`) does not fit.
A contract constrains the run-time invocations of this particular Operation instance and reads this instance's state.
`ConceptQualifier` would instead qualify the semantic definition (`semanticId`), i.e. every element with the same concept.
`TemplateQualifier` is reserved for elements of kind `Template` (AASd-129).
The service does not enforce `kind`, so models that omit it still work.

The service recognises a contract **by its semantic ID only**, comparing the first key's value exactly.
A qualifier with a contract's `type` but without its semantic ID is not a contract.

> The namespace `https://eclipse.dev/basyx/contracts/…` is a proposal.
> It must be confirmed with the BaSyx maintainers before release, or replaced with a namespace this research project owns.

* An Operation can have any number of pre- and postconditions.
  All preconditions together form one conjunction, and so do all postconditions.
  The service evaluates every contract and reports **all** violated ones, not only the first.
* The value is a bare `LogicalExpression`.
  The `{"$condition": …}` wrapper of a `Query` is **not** used.

Example: an operation `StartJob` with one precondition.

```json
{
  "semanticId": {
    "type": "ExternalReference",
    "keys": [{ "type": "GlobalReference",
               "value": "https://eclipse.dev/basyx/contracts/Precondition/1/0" }]
  },
  "type": "Pre_ProductTypeMatches",
  "valueType": "xs:string",
  "value": "{\"$eq\":[{\"$field\":\"$ov.productType#value\"},{\"$field\":\"$aas#assetInformation.assetType\"}]}"
}
```

### 2.2 Validation at write time

When an `Operation` that carries contract qualifiers is created or replaced (POST, PUT or PATCH on the submodel or the element), the service validates every contract and rejects the request with `400` if:

* `type` is not the prefix of the contract's kind (`Pre_`, `Post_`) followed by a name, or another qualifier of the element has the same `type`;
* `valueType` is not `xs:string`, or `value` does not parse as a `LogicalExpression`;
* a field uses a root that is not allowed (section 3.4);
* `$ov.<name>` names no variable of the operation in a role that is visible (section 3.1);
* `$old.` appears in a precondition.

A valid contract that this server cannot evaluate correctly yet (a `$match` over several `$sme` elements, section 3.4) is refused with `500 SMREPO-CONTRACT-UNSUPPORTED` instead: the request is correct, the server is at fault.

Invocation still validates every contract defensively, because data written by older versions or by bulk imports may bypass these checks (section 5).

## 3. Expression language extensions

### 3.1 `$ov`: operation variables

Syntax, identical to `$sme` with a different root:

```
$ov[.<idShortPath>]#<attribute>
attribute ∈ { value, valueType, idShort, language,
              semanticId…, supplementalSemanticIds… }   // same set as $sme
```

The value of an operation variable is an **arbitrary submodel element**: a `Property`, but equally a `SubmodelElementCollection`, a `SubmodelElementList`, an `Entity`, a `MultiLanguageProperty`, a `Range`, a `ReferenceElement`, a `File`, and so on.
`$ov` therefore treats the visible operation variables of a phase (section 3.1 table below) as the top-level elements of a **virtual submodel**, and reads them exactly as `$sme` reads the elements of a stored submodel:

* `<idShortPath>` starts with the idShort of an operation variable's value and navigates into it through collections, lists (`[i]`, `[]`) and entity statements, e.g. `$ov.recipe.items[].temp#value` for a collection argument `recipe` that holds a list `items`.
  Constraint AASd-134 guarantees that the idShorts of all input, output and inoutput variables of an Operation are unique, so the first segment is unambiguous.
* Without an idShortPath, `$ov#<attribute>` ranges over all visible variable values and every element inside them, at any depth, as `$sme#<attribute>` does over a submodel.
* Every attribute has the meaning it has for `$sme`, so a contract reads the same whether a value arrives as an argument or is stored in the submodel.
  In particular, `#value`, `#valueType` and `#language` have a value only on a `Property` or a `MultiLanguageProperty` (one match per language string), exactly like the SQL mapping of `$sme#value`.
  On any other element, e.g. `$ov.recipe#value` for a collection, the field matches nothing (the empty set, section 3.8.2), as `$sme.recipe#value` would.
  `#idShort`, `#semanticId…` and `#supplementalSemanticIds…` are read from every element kind.

What `$ov` can see:

| Variable kind | In a precondition    | In a postcondition                 | `$old.$ov` (postconditions only) |
|---------------|----------------------|------------------------------------|----------------------------------|
| input         | request value        | request value                      | request value                    |
| inoutput      | request value        | value returned by the delegate     | request value                    |
| output        | not visible (error)  | value returned by the delegate     | not visible (error)              |

For value-only invocations (`/invoke/$value`), `$ov` is bound after `operationRequestFromValueOnly` has converted the request, so both endpoint families behave the same.

### 3.2 `$old.`: values at invocation time

Allowed only in postconditions.
It is a prefix of a field:

```
$old.$sme.<idShortPath>#<attribute>
$old.$sm#<attribute>
$old.$aas#<attribute>
$old.$ov.<idShortPath>#<attribute>
```

A field always ends in `#<attribute>`, so it compares scalar values, never whole elements.
With wildcards, however, an `$old.` field denotes a **set** of scalars that belong to a structure, e.g. `$old.$sme.Batches[].status#value` over a `SubmodelElementList` of collections.
`$match` correlates these scalars through their position in that structure, so storing loose literals is not enough.

The snapshot therefore stores **serialized elements**, not literals.
Before delegation, the service determines for every `$old.` field its *anchor*, i.e. the longest prefix of its idShortPath without a wildcard:

| `$old.` field                                  | Anchor that is serialized                                          |
|------------------------------------------------|--------------------------------------------------------------------|
| `$old.$sme.Drive.TargetRpm#value`              | the element `Drive.TargetRpm`                                      |
| `$old.$sme.Batches[].status#value`             | the element `Batches`, the whole list with its items               |
| `$old.$sme#value` (no path)                    | all elements of the submodel                                       |
| `$old.$sm#semanticId.keys[0].value`            | the submodel's own attributes, without its elements                |
| `$old.$aas#assetInformation.assetType`         | the AAS, without its submodel references' targets                  |
| `$old.$ov.recipe.items[].temp#value`           | the values of all input and inoutput variables of the request, as submodel elements |

Anchors that are contained in other anchors are merged.
Each anchor is read through the existing persistence layer, with the caller's `context.Context`, and serialized to Part 1 JSON with `jsonization`, exactly as the GET endpoints return it.
This is the **snapshot**.

The values of the input and inoutput variables are stored in the snapshot as well, as the serialized submodel elements they are, so that `$old.$ov` resolves the same structured value (with its wildcard positions) as `$ov` would have resolved before delegation, also when the result is checked by the background goroutine of an asynchronous invocation.
For an inoutput variable this is essential: `$ov` reads the value returned by the delegate, `$old.$ov` the value that was sent.

When the postconditions are evaluated, the snapshot is deserialized with `jsonization`, and every `$old.` field is resolved against it by the same in-memory resolver that resolves `$ov` against the operation variables (section 3.8.2).

* **Synchronous invocation:** the snapshot is a Go value held in memory for the duration of the request.
* **Asynchronous invocation:** the snapshot is persisted in its own table, one row per invocation (section 6).
  The **database** deletes the row as soon as the job leaves the state `Running`, no matter which process ends the job, and even if the process that started it has died (section 6).

If no postcondition uses `$old.`, no snapshot is taken and no row is written.

### 3.3 Scope of `$sm`, `$sme` and `$aas`

| Root   | Refers to                                                                     |
|--------|-------------------------------------------------------------------------------|
| `$sm`  | The submodel that contains the invoked Operation                              |
| `$sme` | Elements of that submodel; `<idShortPath>` is relative to the submodel root   |
| `$aas` | The AAS given in the `/shells/{aasIdentifier}/…` superpath, if the call came through it. Otherwise the **single** AAS whose `submodels` reference this submodel |

If a contract uses `$aas` and no AAS, or more than one AAS, references the submodel, the contract **cannot be evaluated** (section 3.6).
The error message says why (`no AAS references the submodel` / `n AAS reference the submodel; invoke through /shells/{aasIdentifier}/…`).

`$sm`, `$sme` and `$aas` always read the **current** state: before delegation for preconditions, after delegation for postconditions.

### 3.4 Allowed roots

| Context        | Allowed roots                                                       |
|----------------|---------------------------------------------------------------------|
| Precondition   | `$ov`, `$sm`, `$sme`, `$aas`                                        |
| Postcondition  | the above + `$old.$ov`, `$old.$sm`, `$old.$sme`, `$old.$aas`        |
| Query endpoints (`/query/…`), ABAC rules | unchanged: `$ov` and `$old.` are **rejected** |

`$cd`, `$aasdesc`, `$smdesc` and `$bd` are rejected in contracts, because no object of these kinds belongs to an operation invocation (see open question 2).

A `$match` whose `$sme` fields (without `$old.`) name **two or more different Submodel Elements** is refused with `500 SMREPO-CONTRACT-UNSUPPORTED`, e.g. `$sme.Batches[].id#value` together with `$sme.Batches[].status#value`, or `$sme.Inventory.Available#value` together with `$sme.Inventory.Reserved#value`.
The SQL translation of the Query Language correlates all conditions of a `$match` on one element row, so such a `$match` would always be false (see section 3.8.3 and open question 6).
The contract itself is valid; the limitation is a **server defect**, so the status is `500`, not `400`, and the code differs from `SMREPO-CONTRACT-INVALID`.
It applies on write (the Operation is not stored) and, for contracts stored before, at invocation.
If an Operation has both defective and unsupported contracts, the defects are reported first (`400 SMREPO-CONTRACT-INVALID` on write), because the modeller has to fix them anyway.
A `$match` over one element (e.g. its `#idShort`, `#value` and `#semanticId…`, or `$sme` fields without an idShortPath) and a `$match` over `$old.$sme` fields, which are resolved in memory, are allowed.

### 3.5 Any valid logical expression

Apart from the roots, a contract can be **any** valid `LogicalExpression`, with the same meaning as in the Query Language:

* wildcards `[]` in idShortPaths and reference keys, e.g. `$sme.Batches[].status#value`;
* `$sme` without an idShortPath (`$sme#value`: any element of the submodel);
* `$match`, which binds the same wildcard to the same item in all its conditions (over `$sme`, only within one element, section 3.4);
* all operators, casts and literals of the grammar.

The extended roots follow the same rules: `$ov.batchIds[]#value` and `$old.$sme.Batches[].status#value` are both valid.

### 3.6 Semantics

Contracts have exactly the semantics of the Query Language:

* A field denotes the **set** of values it matches; that set can be empty.
* A comparison holds if **some** combination of values of its fields satisfies it (existential quantification); with an empty set it is `false`.
* Within `$match`, every occurrence of the same wildcard path is bound to the same item.
* `$and`, `$or` and `$not` are ordinary two-valued logic.
  A statement about every item is written as `$not` of the existential negation, e.g. "no batch has a status other than `done`".

So a missing element, a missing argument or an element the caller may not read (section 3.8.5) is just an empty set, not an error.
**A contract holds if and only if it evaluates to `true`.**

A contract **cannot be evaluated**, which is different from being `false`, only when:

* it uses `$aas` and there is no unique AAS (section 3.3), or
* replacing its in-memory fields would exceed the limit on comparisons (section 3.8.3).

The message then names the reason.

### 3.7 Typing of in-memory values

The in-memory resolver (section 3.8.2) yields, for every `$ov` and `$old.` field, the set of scalar values it matches, each with its wildcard positions.
Each scalar is substituted into the expression as a literal, typed by the `valueType` of the element it comes from:

| `valueType`                                                        | Literal        |
|--------------------------------------------------------------------|----------------|
| `xs:boolean`                                                       | `$boolean`     |
| numeric XSD types (`xs:int`, `xs:double`, `xs:decimal`, …)         | `$numVal`      |
| `xs:dateTime`, `xs:date`                                           | `$dateTimeVal` |
| `xs:time`                                                          | `$timeVal`     |
| everything else, and non-value attributes (`idShort`, `semanticId…`) | `$strVal`    |

Explicit casts (`$numCast`, `$strCast`, …) then behave as in the Query Language.
The implicit-cast rules of `logical_expression_to_sql.go` are the reference: a comparison between a substituted literal and a stored value must give the same result as a comparison between two stored values, and tests check this (T-U5).

### 3.8 Evaluation strategy

#### 3.8.1 The problem

The operands of a contract come from two different places:

| Operand          | Where its data is                                                              |
|------------------|--------------------------------------------------------------------------------|
| `$ov`            | in memory: the operation variables of the request, or of the delegate's result |
| `$old.`          | in memory: the snapshot, deserialized into SDK objects (section 3.2)           |
| `$sm`, `$sme`, `$aas` | in the database: the current state                                        |

The database already implements the whole Query Language for `$sm`, `$sme` and `$aas` (`logical_expression_to_sql.go`): casts, wildcards, `$match`, and the caller's access rules.
We do not want to implement that a second time in Go.
But the database cannot see `$ov` and `$old.`, because their data is not stored there.

The strategy therefore has two steps:

1. Replace every `$ov` and `$old.` field by the constant values it denotes, and compute in Go whatever then needs no database.
2. Hand what is left, which only refers to `$sm`, `$sme` and `$aas`, to the existing SQL translator.

The preconditions are evaluated this way before delegation, and the postconditions after delegation.
Each of the two runs is called a **phase** below.

#### 3.8.2 Step 1a: resolve in-memory fields

A **resolver** takes an in-memory field and the SDK objects it refers to:

* for `$ov`: the values of the operation variables that are visible in the phase (table in section 3.1), as the top-level elements of a virtual submodel;
* for `$old.$sme`, `$old.$sm` and `$old.$aas`: the elements, submodel and AAS deserialized from the snapshot;
* for `$old.$ov`: the values of the input and inoutput variables of the request, deserialized from the snapshot.

`$ov`, `$old.$ov` and `$old.$sme` share one navigation over submodel elements, so they all behave like `$sme` (section 3.1).
It navigates the idShortPath through collections, lists and entities, and returns a **list of matches**.
Each match has three parts:

* the scalar value of the requested attribute (e.g. `#value`);
* the `valueType` of the element it comes from (for typing, section 3.7);
* the **position** of every wildcard on the way, e.g. `{Batches[]: 1}` for the second item of the list `Batches`.

Examples, with the request `StartJob(productType = "WidgetA", quantity = 100)` and a snapshot of a `SubmodelElementList` `Batches` of collections with the properties `id` and `status`:

| Field                                  | Matches                                                                              |
|----------------------------------------|--------------------------------------------------------------------------------------|
| `$ov.quantity#value`                   | `[(100, xs:int, {})]`                                                                |
| `$ov.missing#value`                    | `[]` (the empty set)                                                                 |
| `$old.$sme.Batches[].status#value`     | `[("ready", xs:string, {Batches[]: 0}), ("inProduction", xs:string, {Batches[]: 1})]` |
| `$old.$sme.Batches[].id#value`         | `[("B-17", xs:string, {Batches[]: 0}), ("B-18", xs:string, {Batches[]: 1})]`          |

#### 3.8.3 Step 1b: replace fields by literals

The fields are replaced bottom-up, for each comparison (`$eq`, `$ne`, `$gt`, `$ge`, `$lt`, `$le`, `$contains`, `$starts-with`, `$ends-with`, `$regex`, `$boolCast`) on its own.
The rules follow directly from the existential semantics of section 3.6.

**A comparison outside `$match`** whose in-memory fields have the matches `M1, …, Mk`:

* If one of them has no match, the comparison is `false` (an empty set satisfies nothing), and it is replaced by `{"$boolean": false}`.
* Otherwise, one copy of the comparison is made for every combination of matches (the cross product `M1 × … × Mk`), with each field replaced by its literal.
  The comparison is replaced by the `$or` of the copies; a single copy needs no `$or`.

Fields of `$sm`, `$sme` and `$aas` in the same comparison stay as they are, and step 2 handles them.

Example: `{"$le": [{"$field": "$ov.quantity#value"}, {"$field": "$sme.Capacity.MaxBatchSize#value"}]}` becomes

```json
{"$le": [{"$numVal": 100}, {"$field": "$sme.Capacity.MaxBatchSize#value"}]}
```

Example: `{"$eq": [{"$field": "$old.$sme.Batches[].status#value"}, {"$strVal": "released"}]}` ("some batch was already released") becomes

```json
{"$or": [
  {"$eq": [{"$strVal": "ready"},        {"$strVal": "released"}]},
  {"$eq": [{"$strVal": "inProduction"}, {"$strVal": "released"}]}
]}
```

**A `$match`** requires that all its conditions hold for the *same* position of each wildcard.
So the positions are chosen once for the whole `$match`, not per comparison:

1. Collect the distinct in-memory wildcard paths in the `$match`, e.g. `$old.$sme.Batches[]`.
2. For every combination of positions that occurs in the matches (here: position 0 and position 1), make one copy of the whole `$match`.
   In that copy, each in-memory field is replaced by its match at exactly those positions.
3. The `$match` is replaced by the `$or` of the copies.

Wildcards of `$sm`, `$sme` and `$aas` inside the `$match` are left alone, so each copy remains a `$match` and SQL keeps correlating them.

The SQL translation, however, correlates the conditions of a `$match` only on **one** element row.
A `$match` that would correlate **different** `$sme` elements through a shared wildcard position, such as `$sme.Batches[].id#value` and `$sme.Batches[].status#value`, would require one row to be both `Batches[i].id` and `Batches[i].status`, and would always be false.
Such a `$match` is therefore refused with `500 SMREPO-CONTRACT-UNSUPPORTED` (section 3.4) until the translator supports it (open question 6).
Contracts that need to correlate several properties of one item model the item as one element, e.g. a Property whose `idShort` is the item's id and whose `value` is its status (see `ReleaseBatch` in section 10.1).

In memory, fields **without** an idShortPath (e.g. `$old.$sme#idShort` and `$old.$sme#value`) inside one `$match` bind to the **same** element, exactly as SQL binds `$sme#idShort` and `$sme#value` to the same row.
The resolver gives every element of such a field a position under a key of its root (e.g. `$old.$sme#`), so the positions are chosen once for the whole `$match` like wildcard positions.

Example: over such a snapshot, the postcondition "the released batch was `ready` when the call was accepted",

```json
{"$match": [
  {"$eq": [{"$field": "$old.$sme.Batches[].id#value"},     {"$field": "$ov.batchId#value"}]},
  {"$eq": [{"$field": "$old.$sme.Batches[].status#value"}, {"$strVal": "ready"}]}
]}
```

becomes, for `batchId = "B-17"`,

```json
{"$or": [
  {"$match": [{"$eq": [{"$strVal": "B-17"}, {"$strVal": "B-17"}]},
              {"$eq": [{"$strVal": "ready"}, {"$strVal": "ready"}]}]},
  {"$match": [{"$eq": [{"$strVal": "B-18"}, {"$strVal": "B-17"}]},
              {"$eq": [{"$strVal": "inProduction"}, {"$strVal": "ready"}]}]}
]}
```

Combining the positions *independently* for each comparison would also accept "some batch has id `B-17`" and "some *other* batch is `ready`", which is exactly what `$match` must rule out.

`$not`, `$and` and `$or` need no rule of their own: their operands are replaced, and they keep their meaning.
For example, `$not` around a comparison over a list means "no item satisfies the comparison", as in the Query Language.

**Limit.**
The number of copies grows with the product of the match counts.
If a phase would produce more than `contracts.maxExpandedComparisons` comparisons (default `10000`), the contract **cannot be evaluated** (section 3.6), and nothing is sent to the database.
This bounds memory and the size of the SQL for large lists.

#### 3.8.4 Step 1c: fold constants

After step 1b, many comparisons have only literals, e.g. `{"$gt": [{"$numVal": 100}, {"$numVal": 0}]}`.
The existing simplifier (`SimplifyForBackendFilterNoResolver`) computes them in Go and then simplifies the logic: `false` in an `$and` makes it `false`, `true` in an `$or` makes it `true`, `$not` of a constant is a constant, and so on.

Each contract then ends up in one of two forms:

* a **constant** `true` or `false`: it is decided, and step 2 skips it;
* a **residual** expression that still contains fields of `$sm`, `$sme` or `$aas`.

The simplifier must compare two literals exactly as SQL compares a literal with a stored value; tests check this (T-U5).

#### 3.8.5 Step 2: evaluate the residuals in the database

All residual contracts of the phase go into **one** `SELECT`, built with goqu, with one boolean column per contract:

```sql
SELECT
  EXISTS (<the translator's query for residual 1, restricted to this submodel>) AS contract_1,
  EXISTS (<the translator's query for residual 3, restricted to this submodel>) AS contract_3
```

* Each `EXISTS` is produced by the existing translator, which already generates the joins, wildcard handling, `$match` correlation and casts for `/query`.
* The query is **restricted** to the Operation's submodel (`submodel.id = <its id>`), and, for residuals that use `$aas`, to the AAS found in section 3.3 (`aas.id = <its id>`).
* The query runs with the caller's `context.Context` and their access rules, as `/query` does (`auth.WithAuthorizedQuery`): elements the caller may not read are invisible, so a contract can neither reveal nor use them.
* One column per contract lets the error message name every violated contract (section 5).
* A phase in which every contract was decided in step 1 sends no query at all.

Example, the three preconditions of `StartJob(WidgetA, 100)`:

| Contract                                                         | After step 1                                                      | Step 2                         |
|------------------------------------------------------------------|-------------------------------------------------------------------|--------------------------------|
| `$ov.productType#value == $aas#assetInformation.assetType`       | `"WidgetA" == $aas#assetInformation.assetType`                    | column `contract_1`            |
| `$ov.quantity#value > 0`                                         | `true`                                                            | none                           |
| `$ov.quantity#value <= $sme.Capacity.MaxBatchSize#value`         | `100 <= $sme.Capacity.MaxBatchSize#value`                         | column `contract_3`            |

The single query returns `contract_1` and `contract_3`.
The preconditions hold if both are `true`.

**Open point to check first.**
The translator already supports `$sm` and `$sme` under an AAS root (`ContextWithAASHierarchyQueries`), but it is not yet known whether it can be restricted to one specific submodel and one specific AAS at the same time.
A spike checks this before the implementation starts; if it cannot, the restriction is added to the translator.

## 4. Invocation flow

### 4.1 Synchronous (`/invoke`, `/invoke/$value`, `/shells/…/invoke…`)

```
prepareOperationDelegation        (existing: load element, URL, timeout, ETag check)
parseContracts(element)           → contract defect?               → 500
evaluate(preconditions)           → false / cannot be evaluated?   → 400 (no delegation)
captureOldSnapshot(post)          → error?                         → 500 (no delegation)
delegate                          (existing)
  not successful (see 1.1)        → pass through as today, no postconditions
evaluate(postconditions)          → false / cannot be evaluated    → 500
return 200 with the delegate's OperationResult                     (unchanged)
```

### 4.2 Asynchronous (`/invoke-async`, `/invoke-async/$value`, `?async=true`)

Steps up to and including the precondition check run **before** the `202`: a violated precondition returns `400` immediately and creates no job.

```
prepare, parse, preconditions     as in 4.1 (synchronous response)
asyncJobManager.Start             (existing)
captureOldSnapshot + persist      in the request, only while the job is Running; failure → 500, job is marked Failed
202 Accepted
── background ──
delegate
  not successful                  → existing failure handling
evaluate postconditions           (snapshot loaded from the table)
  violated / error                → asyncJobManager.Fail(500, OperationResult{Failed, success=false, messages})
  holds                           → CompletePayload (existing)
                                  every one of these state changes leaves Running,
                                  so the trigger of section 6 deletes the snapshot row
                                  in the same transaction
```

The application never deletes the snapshot itself.
The postconditions are evaluated *before* the job's state is changed, so the snapshot is still there when they need it.

The snapshot is captured *before* the `202`, so "old" means the state at the moment the invocation was accepted.
This is the same moment as in the synchronous case.

### 4.3 Which AAS `$aas` refers to

The four superpath handlers of the AAS repository (`InvokeOperation*AasRepository`) already verify in `checkNestedSubmodel` that the AAS exists, that the caller may read it, and that it references the submodel.
They then call the submodel service, which is held as the concrete type `*submodelapi.SubmodelRepositoryAPIAPIService`.
The verified AAS is passed to it **explicitly**:

* The internal invocation path of the submodel service (`prepareOperationDelegation` and the sync and async invoke helpers) gets an explicit parameter `scope invocationScope`, which holds the decoded AAS identifier, or nothing if the call did not come through a superpath.
* The generated `/submodels/…` handlers pass an empty scope.
  The AAS is then resolved as in section 3.3.
* New exported methods on the submodel service (one per invoke variant, e.g. `InvokeOperationInShell(ctx, aasIdentifier, …)`) are used by the superpath handlers, which pass the decoded and verified identifier.
  The generated `Servicer` interface stays as generated.
* For async invocations the scope stays with the background worker, like the request itself.

The identifier is **not** carried in `context.Context`: per `AGENTS.md`, the context carries security information, not request data.

## 5. Error reporting

Every error body is a Part 2 `Result` with `messages[]`, created through the existing `newAPIErrorResponse` / `common.NewErrorResponse`.
For asynchronous invocations, the messages go into the `OperationResult` of the job (the existing `failedOperationResult`).

| Situation                                                  | HTTP | Async job state | Error code                         |
|------------------------------------------------------------|------|-----------------|------------------------------------|
| Precondition `false`                                       | 400  | n/a (no job)    | `SMREPO-CONTRACT-PREVIOLATED`      |
| Precondition cannot be evaluated (no unique AAS, comparison limit) | 400 | n/a        | `SMREPO-CONTRACT-PREUNEVALUABLE`   |
| Contract defect (bad JSON, root not allowed)               | 500  | Failed          | `SMREPO-CONTRACT-INVALID`          |
| Contract not supported by the server (`$match` over several `$sme` elements, section 3.4) | 500 | Failed | `SMREPO-CONTRACT-UNSUPPORTED` |
| Snapshot capture or persistence failed                     | 500  | Failed          | `SMREPO-CONTRACT-SNAPSHOT`         |
| Postcondition `false`                                      | 500  | Failed          | `SMREPO-CONTRACT-POSTVIOLATED`     |
| Postcondition cannot be evaluated                          | 500  | Failed          | `SMREPO-CONTRACT-POSTUNEVALUABLE`  |
| Delegate returned a non-successful result (world error)    | unchanged | unchanged | unchanged                     |

Why these codes:

* **400** is listed for every invoke endpoint in the OpenAPI and corresponds to the Part 2 status code `ClientErrorBadRequest`.
  A precondition is part of the request contract.
  `412 Precondition Failed` is deliberately **not** used: in HTTP and in this service it means a failed conditional header (`If-Match`), which is a different concept.
* **500** is listed for every invoke endpoint and corresponds to `ServerInternalError`.
  A violated postcondition is a bug in the supplier.
  `502` (used today for *malformed* delegate results) was considered and rejected: a contract violation is a semantic logic error, not a protocol error of the upstream service.
* A **contract defect** is the server's (modeller's) fault even when it surfaces before delegation, so it is `500`, not `400`.
* An **unsupported contract** is valid but cannot be evaluated correctly by this server; that is a server defect, so it is `500` both on write and at invocation.

Message text (`messageType: Error`, `correlationId` as today):

```
Precondition 2 'Pre_QuantityWithinBatchSize' of Operation 'StartJob' violated:
  {"$le":[{"$field":"$ov.quantity#value"},{"$field":"$sme.Capacity.MaxBatchSize#value"}]}
```

The number is the contract's position among the contracts of its kind on the Operation, counting from 1; the quoted string is its `type`.
If a contract cannot be evaluated, the text gives the reason instead, e.g. `2 AAS reference the submodel; invoke through /shells/{aasIdentifier}/…`.
Values are **not** included: they are already visible to the caller (the request, or state the caller was allowed to read), and leaving them out keeps the messages small and stable.
The expression is included because it is part of the operation's model, which the caller can read.

A postcondition failure returns **no** output arguments: the result is not trustworthy.

## 6. Persistence: snapshot table for asynchronous invocations

A new patch `database/patches/1_2_5.sql` (the only patch of this PR), registered in `cmd/basyxconfigurationservice/main.go`, with the schema version updated in `internal/common/database.go`:

```sql
CREATE TABLE IF NOT EXISTS operation_contract_snapshot (
  handle_id  TEXT PRIMARY KEY REFERENCES async_job(handle_id) ON DELETE CASCADE,
  snapshot   JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE OR REPLACE FUNCTION cleanup_terminal_operation_contract_snapshot()
RETURNS TRIGGER AS $$
BEGIN
  IF OLD.execution_state = 'Running' AND NEW.execution_state <> 'Running' THEN
    DELETE FROM operation_contract_snapshot WHERE handle_id = NEW.handle_id;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_cleanup_terminal_operation_contract_snapshot ON async_job;
CREATE TRIGGER trg_cleanup_terminal_operation_contract_snapshot
AFTER UPDATE OF execution_state ON async_job
FOR EACH ROW
EXECUTE FUNCTION cleanup_terminal_operation_contract_snapshot();
```

This follows the precedent of `aasx_async_upload` (`database/patches/1_1_18.sql`), which cleans up its staged uploads in the same way.

* One row per asynchronous invocation whose postconditions use `$old.`.
  The row is keyed by the async handle, so it is unique by construction and needs no extra index.
* `snapshot` holds the serialized anchors of section 3.2: `{"submodel": <Part 1 JSON of the submodel without elements, or null>, "elements": {"<idShortPath>": <Part 1 JSON of the element>}, "aas": <Part 1 JSON of the AAS, or null>, "operationVariables": [<Part 1 JSON of the value of each input and inoutput variable of the request>] or null}`.
  Because it is standard Part 1 JSON, it is produced and read with `jsonization` and can be inspected with any AAS tool.
  `operationVariables` is filled only if a postcondition uses `$old.$ov`; it holds the submodel elements themselves (not loose literals), so `$old.$ov` navigates and correlates them like any other element.
  The keys are internal; no column is queried, so the table holds only what it needs.
* **Deletion lives entirely in the database**, so it survives restarts and crashes:
  * Every transition of the job out of `Running` (`Completed`, `Failed`, `Timeout`, `Canceled`) deletes the row in the same transaction, through the trigger.
  * If the process dies while the delegation runs, the job's lease expires.
    The existing recovery (`RecoverAbandoned`, run by the maintenance loop of any instance and when the handle is read) sets the job to `Failed`, and the trigger deletes the row.
    Delegations are not resumed after a restart, so the snapshot is never needed again.
  * When the job itself is deleted (retention cleanup, `DeleteExpired`), `ON DELETE CASCADE` deletes the row as well.
* The row is inserted with `INSERT … SELECT … WHERE async_job.execution_state = 'Running'`.
  If the job has already left `Running` (e.g. it was recovered while the request was still writing the snapshot), nothing is inserted, so no row can be orphaned.
* All SQL goes through goqu.

The in-memory `asyncjob` manager, used when no database is configured, keeps the snapshot in memory together with the job record.
The same `SnapshotStore` interface has two implementations: Postgres and in-memory.

## 7. Submodel invariants

### 7.1 Goal and rule

An **invariant** is a property of a Submodel's state that holds between any two writes, e.g. "every batch has a known status" or "the reserved stock is never negative".
Pre- and postconditions constrain one Operation; an invariant constrains **every** write of the Submodel, whoever makes it.

The service enforces one rule:

> **Every committed state of a Submodel satisfies all of its invariants.**

From this rule follows:

* A write is accepted only if all invariants hold on the state **after** the write.
  Otherwise the write is rejected, and nothing of it is stored.
* **Creating** a Submodel is a write.
  A Submodel whose invariants do not hold on its own initial content is rejected, and the Submodel does not exist afterwards.
* **Adding or changing an invariant** is a write of the Submodel as well.
  The new invariants must hold on the resulting state, so a Submodel written through the service never carries an invariant that is false.
* Only the state after the write counts, not the state before.
  A write that repairs a violated invariant is accepted, e.g. on a state that was written directly into the database, past the service (section 7.4).
* **Deleting** a Submodel checks nothing: there is no state left.
* **Reads** check nothing.

In Eiffel, the class invariant is added to the pre- and postcondition of every exported routine of the class.
The exported routines of a Submodel are its generic write endpoints; the state before every write is committed and thus already satisfies the invariants, and the state after it is the one the client sends.
So a violated invariant means the **client** asked for a state that is not allowed, and the response is `400 Bad Request` (section 7.7), like a violated precondition.

### 7.2 Declaring invariants

An invariant is one `Qualifier` on the **Submodel** itself:

| Qualifier attribute | Invariant                                                                                  |
|---------------------|--------------------------------------------------------------------------------------------|
| `semanticId`        | `ExternalReference` → `GlobalReference` key `https://eclipse.dev/basyx/contracts/Invariant/1/0` |
| `type`              | `Inv_<name>`, unique among the qualifiers of the Submodel                                  |
| `valueType`         | `xs:string` (mandatory)                                                                    |
| `value`             | JSON encoding of a `LogicalExpression`                                                     |
| `kind`              | `ValueQualifier` (recommended, not enforced)                                               |

The rules of section 2.1 apply unchanged: the service recognises an invariant by its semantic ID only, its `type` names it, a Submodel can have any number of invariants, all of them together form one conjunction, every violated invariant is reported, and the value is a bare `LogicalExpression`.
The namespace is subject to open question 1.

An invariant qualifier on a Submodel **element** is rejected on write (section 7.3).
An element-level invariant would be a different feature, and silently ignoring the qualifier would let a model look protected when it is not.

Example: a Submodel `ProductionCell` with two invariants.

```json
{
  "idShort": "ProductionCell",
  "id": "urn:example:sm:ProductionCell",
  "qualifiers": [
    {
      "semanticId": { "type": "ExternalReference", "keys": [{ "type": "GlobalReference",
                      "value": "https://eclipse.dev/basyx/contracts/Invariant/1/0" }] },
      "kind": "ValueQualifier",
      "type": "Inv_ReservedNotNegative",
      "valueType": "xs:string",
      "value": "{\"$ge\":[{\"$field\":\"$sme.Inventory.Reserved#value\"},{\"$numVal\":0}]}"
    },
    {
      "semanticId": { "type": "ExternalReference", "keys": [{ "type": "GlobalReference",
                      "value": "https://eclipse.dev/basyx/contracts/Invariant/1/0" }] },
      "kind": "ValueQualifier",
      "type": "Inv_NoBatchLost",
      "valueType": "xs:string",
      "value": "{\"$not\":{\"$match\":[{\"$eq\":[{\"$field\":\"$sme#semanticId.keys[0].value\"},{\"$strVal\":\"urn:example:concept:Batch\"}]},{\"$eq\":[{\"$field\":\"$sme#value\"},{\"$strVal\":\"lost\"}]}]}}"
    }
  ],
  "submodelElements": [ … ]
}
```

The first invariant says that the reserved stock is not negative.
The second one says that no batch is `lost`: a universal statement, written as `$not` of the existential negation (section 3.6).
A set of allowed statuses ("no batch has a status other than `ready`, `inProduction` or `released`") cannot be written, because the conditions of a `$match` are comparisons and the grammar has no `$not` inside a `$match`.

### 7.3 Expressions

An invariant is a `LogicalExpression` with the semantics of section 3.6.

| Root            | Allowed in an invariant | Why                                                                                     |
|-----------------|-------------------------|-----------------------------------------------------------------------------------------|
| `$sm`           | yes                     | the Submodel that declares the invariant                                                |
| `$sme`          | yes                     | elements of that Submodel; `<idShortPath>` is relative to the Submodel root              |
| `$aas`          | **no**                  | writes of an AAS are not writes of the Submodel, so the invariant could become false without any write that checks it; several AAS can also reference one Submodel |
| `$ov`           | **no**                  | there is no invocation, hence no operation variables                                    |
| `$old.`         | **no**                  | an invariant is about one state, not a transition between two                           |
| `$cd`, `$aasdesc`, `$smdesc`, `$bd` | **no** | as in section 3.4                                                                  |

Because an invariant has no in-memory fields, step 1 of the evaluation strategy (sections 3.8.2–3.8.4) has nothing to replace.
The whole expression is a residual, and it is evaluated in the database exactly as in section 3.8.5, with the differences of section 7.4.
An invariant therefore never "cannot be evaluated": there is no AAS to resolve and no comparison limit to exceed.

The restriction of section 3.4 applies: a `$match` over two or more different `$sme` elements is refused with `500 SMREPO-CONTRACT-UNSUPPORTED`.

**Comparisons of two stored fields.**
Invariants would often relate two elements in one comparison, e.g. `$sme.Inventory.Reserved#value <= $sme.Inventory.Available#value`.
The SQL translator does not support such a comparison at all (`field-to-field comparisons are not supported`): it compares a stored field only with a value.
A comparison whose two operands both read stored fields (`$sm`, `$sme`, `$aas`) is therefore refused with `500 SMREPO-CONTRACT-UNSUPPORTED`, in operation contracts as well as in invariants, until the translator supports it (open question 6).
In operation contracts, `$ov` and `$old.` fields are replaced by values before translation, so a comparison of one of them with a stored field is supported.

Invariants are validated whenever a request carries a Submodel with its qualifiers (POST and PUT of a Submodel, PATCH of a Submodel and of its metadata, an AAS environment or AASX upload).
The request is rejected with `400 SMREPO-CONTRACT-INVALID` if an invariant:

* has a `type` that is not `Inv_` followed by a name, or that another qualifier of the Submodel has too;
* has a `valueType` other than `xs:string`, or a `value` that does not parse as a `LogicalExpression`;
* uses a root other than `$sm` and `$sme`;
* is declared on a Submodel element instead of the Submodel.

### 7.4 Enforcement in the write transaction

Every write of a Submodel already passes through one point.

* Every write transaction records the Submodels it changes with `conditional.Touch(ctx, tx, Ref(KindSubmodel, id), op)`, which is needed to bump their revisions (ETags).
* Every write transaction commits through `common.CommitTransaction`, which flushes the pending revisions with `conditional.FlushTx` and then commits.

These two cover every component that writes Submodels through the Submodel persistence layer: the Submodel Repository endpoints (Submodel, element, metadata, value-only and file attachment writes), the AAS Repository superpaths, the AAS environment and its uploads, the DPP API, and the delegates of Operations, which write through the API like any other client.

The invariants are checked in `common.CommitTransaction`, between `FlushTx` and `tx.Commit`:

```
CommitTransaction(tx)
  FlushTx(tx)                        (existing: revisions, If-Match)     → 412 / 428
  checkInvariants(tx, changed)       for every Submodel that the
                                     transaction changed and that still
                                     exists afterwards                   → 400 / 500, rollback
  tx.Commit()                        (existing)
```

1. `FlushTx` returns, besides what it returns today, the resources the transaction changed that still exist (the ones that get a new revision).
   A deleted Submodel is not among them; a no-op write (`OpNoOp`) is not either, because it does not change the state.
2. `CommitTransaction` calls the commit check registered for each kind of changed resource: `conditional.RegisterCommitCheck(KindSubmodel, check)`.
   `internal/common` cannot import the Submodel Repository, so the check is registered through this hook, once, when a `SubmodelDatabase` is constructed.
   It fails closed: if a transaction changed a Submodel and no check is registered, the commit is refused with `500 COMMON-COMMITTX-NOINVARIANTCHECK`.
3. The check reads the invariant qualifiers of **all** changed Submodels with one query in `tx`.
   The qualifiers of a Submodel are stored as Part 1 JSON in `submodel_payload.qualifiers_payload`; the query selects them by `submodel.submodel_identifier` (unique index) and keeps only rows whose payload contains a qualifier with the invariant semantic ID (JSONB containment `@>`).
   It reads them **after** the write, so invariants added or changed by the write itself count, and removed invariants do not.
   If no changed Submodel has an invariant, the check ends here.
4. For each changed Submodel with invariants, in identifier order, all its invariants go into **one** `SELECT` with one boolean column per invariant, built by the step-2 code of section 3.8.5.
   The query runs in `tx`, so it sees the uncommitted write.
5. If an invariant is `false`, the check returns an `InvariantViolationError`, and `CommitTransaction` rolls back.
   `common.CommitError` keeps the type of this error, as it does for precondition errors, so it is answered with `400` and not wrapped into a `500`.

Because the whole write is rolled back, a rejected write leaves no trace: no element, no revision, no history entry and no event of the outbox, all of which are written in the same transaction.

The If-Match evaluation runs first, so a stale write gets `412` even if it would also violate an invariant: the client must first see the current state before its new state can be judged.

**Evaluation over the whole Submodel.**
Unlike pre- and postconditions, an invariant is evaluated **without** the caller's access rules (no `auth.WithAuthorizedQuery`), restricted only to the Submodel that declares it.
An invariant is a property of the stored state, not of one caller's view of it.
Evaluated through the caller's view, an element the caller may not read would be an empty set, so a caller could break an invariant over elements it cannot see, or be refused because of them in a way that depends on who asks.
The caller's `context.Context` is still passed to the query, for cancellation and tracing; the unfiltered evaluation is an explicit option of the evaluator, not a context without security information.
What this reveals to the caller is described in section 7.7.

**Data written past the service.**
States written directly into the database, or stored before invariants were supported, can violate an invariant.
The service does not scan for them.
The next write of such a Submodel is accepted only if it leaves all invariants true, so a write that repairs the state is accepted and one that leaves it broken is not.

### 7.5 Concurrent writes

Two transactions that write the same Submodel concurrently can each preserve an invariant on its own and still violate it together (write skew).
Example, with the invariant "`Valve.A` or `Valve.B` is `closed`" and both valves `closed`: one transaction opens `A`, the other opens `B`.
Each one checks its own state, in which the other valve is still closed, and both commit.

The check is therefore serialized per Submodel, without new locks:

* `FlushTx` writes the revision of every changed Submodel into `resource_revision`, in a fixed order of the resources.
  This locks the Submodel's revision row until the end of the transaction.
  A second transaction that changes the same Submodel waits on that row until the first one has committed or rolled back.
* Write transactions run in `READ COMMITTED`.
  In PostgreSQL, each statement of such a transaction sees every transaction that committed before the statement started.
* The invariant query runs **after** `FlushTx`.
  So when the second transaction evaluates its invariants, the first one has committed, and the query sees the state with **both** writes.

In the example, the second transaction sees both valves open and is rejected with `400`.
At no time do two transactions check the invariants of the same Submodel against states that miss each other's writes.

Lock order does not change: the revision rows are locked in the fixed order `FlushTx` already uses, and the invariant query reads without locking.

### 7.6 Operations and invariants

The writes of a delegate are ordinary writes, so each one is checked on its own.
A delegate whose write would violate an invariant receives `400 SMREPO-INVARIANT-VIOLATED` for that write; how it reports this in its result is its own business (section 1.1).

The invocation of an Operation does not check the invariants again:

* before the delegation, the current state satisfies them, because it was committed;
* after the delegation, the state satisfies them for the same reason, whatever the delegate wrote.

Pre- and postconditions can therefore rely on the invariants without repeating them.

### 7.7 Error reporting

| Situation                                                                                   | HTTP | Error code                         |
|---------------------------------------------------------------------------------------------|------|------------------------------------|
| An invariant is `false` after the write                                                      | 400  | `SMREPO-INVARIANT-VIOLATED`        |
| The request carries a defective invariant (section 7.3)                                     | 400  | `SMREPO-CONTRACT-INVALID`          |
| A stored invariant is defective (written past the service), found when another write is checked | 500  | `SMREPO-CONTRACT-INVALID`          |
| The invariant is valid but not supported by the server (section 7.3)                        | 500  | `SMREPO-CONTRACT-UNSUPPORTED`      |
| The invariant query fails                                                                    | 500  | `SMREPO-INVARIANT-EVALUATE`        |
| A transaction changed a Submodel, but no invariant check is registered (section 7.4)        | 500  | `COMMON-COMMITTX-NOINVARIANTCHECK` |

A write that carries a defective invariant is the client's fault (`400`).
A defective invariant that is already stored is not the fault of a client that writes an element, so it is `500`, as in section 2.2.

The body is a Part 2 `Result`, as in section 5.
For a write that changes several Submodels in one transaction (an AAS environment or AASX upload), there is one message per violated invariant, and each message names its Submodel.

```
Invariant 2 'Inv_NoBatchLost' of Submodel 'urn:example:sm:ProductionCell' violated:
  {"$not":{"$match":[ … ]}}
```

**What the caller learns.**
The response tells whether the state after the write would satisfy the invariants, evaluated over the whole Submodel (section 7.4).
A caller who may write the Submodel but not read some of its elements can thus learn one bit about those elements per write attempt.
This is inherent in enforcing an invariant over elements the caller cannot see, and the caller needs write access to the Submodel to ask.
The message contains the invariant's name and expression only if the caller may read the Submodel's qualifiers; otherwise it names the invariant by its position only (`Invariant 2 of Submodel '…' violated`).
Access rules cannot hide the qualifiers of a Submodel on their own (they are not a filterable fragment), so the service discloses the expression if access rules are off, or if the Submodel is visible under the caller's `READ` formula.
A write request may not carry a `READ` formula; then the expression is not disclosed (fail closed).

### 7.8 Cost

* A write of a Submodel without invariants costs one extra indexed query per transaction (step 3 of section 7.4), regardless of how many Submodels it changes.
* A write of a Submodel with invariants costs one more query per such Submodel, with one `EXISTS` per invariant.
* Reads cost nothing.

If contract checking is switched off (open question 5), invariants are not checked either.

## 8. Architecture

New package `internal/submodelrepository/contracts`:

| File                 | Responsibility                                                                   |
|----------------------|----------------------------------------------------------------------------------|
| `semantics.go`       | Semantic ID constants, recognising qualifiers                                    |
| `parse.go`           | Qualifier → `Contract{Kind, Index, Name, Expression}`; write-time validation (2.2, 3.4) |
| `operands.go`        | Walks an expression and collects `$ov`, `$sm`, `$sme`, `$aas` and `$old.` operands |
| `resolver.go`        | Step 1a (section 3.8.2): in-memory resolver of `$ov` and `$old.` fields against SDK objects, with wildcard positions |
| `substitute.go`      | Steps 1b and 1c (sections 3.8.3, 3.8.4): literals for in-memory fields, `$match` positions, limit, folding |
| `evaluate_sql.go`    | Step 2 (section 3.8.5): one `SELECT` per phase with one boolean column per contract; resolves the AAS |
| `snapshot.go`        | Anchors of `$old.` fields, capture through the persistence layer and `jsonization`, `SnapshotStore` (Postgres via goqu, and in-memory) |
| `errors.go`          | Maps outcomes to `gen.ImplResponse` (sections 5 and 7.7)                        |
| `invariants.go`      | Section 7: parses and validates invariant qualifiers of a Submodel; the commit check of section 7.4 (one query for the invariants of all changed Submodels, one evaluation query per Submodel, without the caller's access rules) |

Changes in existing code:

* `grammar`:
  * accept `$ov.…` and `$old.<root>…` in `ModelStringPattern`;
  * add `RejectContractOperands(expr)`, called from the query endpoints and when ABAC rules are loaded, so that the new operands cannot reach SQL generation.
* `api_submodel_repository_api_service.go`: the hooks of section 4 in `InvokeOperationSubmodelRepo`, `InvokeOperationValueOnly`, `startPreparedOperationAsync` and `executePreparedOperationAsync`.
  `preparedOperationDelegation` gets a `contracts` field.
* Element write paths: call the write-time validation (2.2).
* AAS repository superpath invoke handlers: call the new scoped invoke methods with the verified AAS identifier (4.3).
* `internal/common/conditional`: `FlushTx` also returns the changed resources that still exist; `RegisterCommitCheck(kind, check)` (section 7.4).
* `internal/common.CommitTransaction`: runs the registered commit checks between `FlushTx` and `tx.Commit`, and fails closed for a changed Submodel without a registered check; `CommitError` keeps the type of every error that determines its own HTTP status (`StatusError`), such as `InvariantViolationError`.
* `internal/common/model.NewErrorResponse`: an error that implements `MessagesError` yields one message per text (one per violated invariant).
* `SubmodelDatabase` constructors: register the invariant check once.
* Submodel write paths (Submodel POST, PUT and PATCH, metadata PATCH, AAS environment and AASX upload): call the write-time validation of invariants (7.3).
  It is called in the persistence layer (`SubmodelDatabase`), so it covers every component that writes Submodels; element writes refuse invariant qualifiers through the existing contract validation of elements.
* Step 2 of the evaluator (`evaluate_sql.go`): an explicit option to evaluate without the caller's access rules, used only by invariants.

Performance: without contract qualifiers, the only extra work is one loop over the qualifiers, and there are no extra queries.
With contracts, each phase issues at most one evaluation query (plus one AAS lookup if `$aas` is used, and the reads of the snapshot anchors).
For the cost of invariants, see section 7.8.

## 9. Known limitations

* **No atomicity.**
  Delegation is an HTTP call, so the state cannot be locked between the precondition check, the delegation and the postcondition check.
  Concurrent writers can make a correct implementation look as if it violated a postcondition, or make a precondition stale.
  This is inherent in delegation and is stated in the API documentation.
* **No arithmetic.**
  The Query Language has no `+`/`-`, so `new = old + q` cannot be written.
  Postconditions use orderings (`new ≥ old`) and equalities with inputs or outputs.
* Like the Query Language, contracts quantify existentially; universal statements need `$not` (section 3.6).
* **No multi-request transactions.**
  Every single write must leave the invariants true.
  A change that passes through a forbidden intermediate state must be made in one request, e.g. one PATCH of the Submodel's values or one PUT of the enclosing collection, instead of a sequence of element writes.
  This applies to the delegates of Operations as well.
* **No counting.**
  The Query Language cannot count, so "at most one batch is `inProduction`" cannot be written as an invariant.
* **Writes past the service are not checked.**
  Invariants guard the writes that go through the Submodel persistence layer; a state written directly into the database is only judged at the next write through the service (section 7.4).

## 10. Test plan

The tests use a submodel `urn:example:sm:ProductionCell` that belongs to an AAS with `assetInformation.assetType = "urn:example:type:WidgetA"`, and an `httptest` delegate (the same pattern as `delegation_operation_integration_test.go`).
The delegate implements each operation **correctly** by default.
A request header that the test sets switches it to a **buggy** variant, which breaks a postcondition while still returning `success: true`.

Submodel state used by the contracts:

```
Capacity.MaxBatchSize = 500            (xs:int)
Limits.MaxRpm         = 3000.0         (xs:double)
Drive.TargetRpm       = 0.0            (xs:double; written by SetTargetSpeed)
JobState.CurrentProduct = ""           (xs:string; written by StartJob)
Inventory.Available   = 120            (xs:int)
Inventory.Reserved    = 30             (xs:int)
Batches.B17           = "ready"        (xs:string)
Batches.B18           = "inProduction" (xs:string)
                                       (SubmodelElementCollection of Properties: idShort = batch id,
                                        value = status, semanticId = urn:example:concept:Batch)
```

### 10.1 Operations

| Operation | Variables | Preconditions | Postconditions | Correct delegate | Buggy delegate |
|-----------|-----------|---------------|----------------|------------------|----------------|
| `StartJob` | in `productType: xs:string`, in `quantity: xs:int`; out `jobId: xs:string` | `$ov.productType#value == $aas#assetInformation.assetType`; `$ov.quantity#value > 0`; `$ov.quantity#value <= $sme.Capacity.MaxBatchSize#value` | `$ov.jobId#value` `$starts-with` `"JOB-"`; `$sme.JobState.CurrentProduct#value == $ov.productType#value` | writes `CurrentProduct`, returns `JOB-<n>` | returns `job-<n>` (wrong prefix) |
| `SetTargetSpeed` | in `rpm: xs:double` | `$ov.rpm#value >= 0`; `$ov.rpm#value <= $sme.Limits.MaxRpm#value` | `$sme.Drive.TargetRpm#value == $ov.rpm#value` (the stored *command*, not the measured speed) | writes `TargetRpm` | writes `rpm / 60` (unit mix-up) |
| `ReserveMaterial` | in `quantity: xs:int`; out `remainingAvailable: xs:int` | `$ov.quantity#value > 0`; `$ov.quantity#value <= $sme.Inventory.Available#value` | `$sme.Inventory.Reserved#value >= $old.$sme.Inventory.Reserved#value`; `$ov.remainingAvailable#value <= $old.$sme.Inventory.Available#value`; `$ov.remainingAvailable#value >= 0` | updates both, returns the new available stock | adds the quantity to `remainingAvailable` instead of subtracting it |
| `NormalizeRecipe` | inout `recipeVersion: xs:int` | `$ov.recipeVersion#value >= 1` | `$ov.recipeVersion#value >= $old.$ov.recipeVersion#value` | returns the version + 1 | returns the version − 1 |
| `ReleaseBatch` | in `batchId: xs:string` | `$match`: `$sme#semanticId.keys[0].value == "urn:example:concept:Batch"`, `$sme#idShort == $ov.batchId#value` and `$sme#value == "ready"` (one batch element is that batch and ready) | the same `$match` over `$old.$sme` (the released batch was ready when the call was accepted); the same `$match` with `"released"`; `$not` of the same `$match` with `$sme#idShort != $ov.batchId#value` and `"released"` (no other batch was released) | sets the value of that batch to `released` | releases another batch |
| `ScaleRecipe` (structured variables) | inout `recipe: SubmodelElementCollection` holding `title: MultiLanguageProperty` and `steps: SubmodelElementList` of collections with `temp: xs:double` | `$ov.recipe.steps[].temp#value <= $sme.Oven.MaxCelsius#value` is required of every step: `$not` (`$ov.recipe.steps[].temp#value > $sme.Oven.MaxCelsius#value`); `$ov.recipe.title#language == "en"` | `$match`: `$ov.recipe.steps[0].temp#value >= $old.$ov.recipe.steps[0].temp#value`; `$not` (`$ov.recipe.steps[].temp#value > $sme.Oven.MaxCelsius#value`) | raises every step by 10 °C, capped at the maximum | lowers the first step |
| `HeatOven` (world error) | in `targetCelsius: xs:double` | `$ov.targetCelsius#value <= 250` | `$sme.Oven.Setpoint#value == $ov.targetCelsius#value` | for `240`, reports `success: false`, message `over-temperature trip` and writes **no** setpoint | – |

### 10.2 Integration tests (`internal/submodelrepository/integration_tests/operation_contracts_integration_test.go`)

Happy paths (sync and async, normal and `$value` variants, table-driven):

* T-H1 `StartJob(WidgetA, 100)` → 200, `jobId = JOB-1`, `CurrentProduct = WidgetA`.
* T-H2 `SetTargetSpeed(1500)` → 200, `TargetRpm = 1500`.
* T-H3 `ReserveMaterial(20)` with `$old` → 200 (sync: in-memory snapshot).
* T-H4 the same, async → `Completed`; the `operation_contract_snapshot` row exists while the delegate blocks (it waits on a test channel) and is gone afterwards.
  While it exists, its `elements` hold the Part 1 JSON of `Inventory.Reserved` and `Inventory.Available`, and it deserializes with `jsonization`.
* T-H5 `NormalizeRecipe(3)` → 200, `recipeVersion = 4`.
* T-H6 `StartJob` through `/shells/{aas}/submodels/{sm}/…` → 200.
* T-H7 An operation without contract qualifiers behaves exactly as before (regression of the existing delegation tests).
* T-H8 `ReleaseBatch(B17)` → 200, `B17` is `released`, `B18` unchanged (`$match` over one element, decided by SQL).
  Async as well: the postconditions read `$old.$sme` without an idShortPath, so the snapshot holds the whole submodel, and the in-memory `$match` binds `#idShort` and `#value` to the same element.
* T-H9 `ScaleRecipe` with a structured inoutput `recipe` → 200, sync and async; in the async case, the snapshot's `operationVariables` hold the Part 1 JSON of the whole collection `recipe`.
  A recipe with a step above `Oven.MaxCelsius` → 400 `SMREPO-CONTRACT-PREVIOLATED`; the buggy delegate → 500 `SMREPO-CONTRACT-POSTVIOLATED`.

Precondition violations (no delegate call; the counter stays at 0):

* T-P1 `StartJob(WidgetB, 10)` → 400 `SMREPO-CONTRACT-PREVIOLATED`, index 1.
* T-P2 `StartJob(WidgetA, 501)` → 400, index 3; `StartJob(WidgetB, 0)` → 400 listing indices 1 **and** 2.
* T-P3 `SetTargetSpeed(-1)` and `SetTargetSpeed(3000.5)` → 400.
* T-P4 `StartJob` without `quantity` → 400 `SMREPO-CONTRACT-PREVIOLATED` (an empty set makes the comparison `false`).
* T-P5 async `StartJob(WidgetB, 10)` → 400 synchronously, and no job exists.
* T-P6 the submodel is referenced by two AASs and invoked through `/submodels/…` → 400 `SMREPO-CONTRACT-PREUNEVALUABLE` with the ambiguity reason; through the superpath → 200.
* T-P7 `ReleaseBatch(B18)` → 400: `B18` exists and some batch is `ready`, but not the same one, so `$match` fails where `$and` would hold.
  Together with T-H8, which only passes if the conditions of the `$match` are correlated rather than always false, this distinguishes `$match` from both `$and` and a constant `false`.

Postcondition violations (buggy delegate):

* T-Q1 `StartJob` with a buggy `jobId` → 500 `SMREPO-CONTRACT-POSTVIOLATED`, no output arguments in the body.
* T-Q2 `SetTargetSpeed` buggy → 500.
* T-Q3 `ReserveMaterial` buggy, sync → 500; async → `Failed`, result `success: false` with the same code, snapshot row deleted.
* T-Q4 `NormalizeRecipe` buggy → 500 (`$old.$ov` on an inoutput).
* T-Q5 the delegate omits the `jobId` output → 500 `SMREPO-CONTRACT-POSTVIOLATED`.
* T-Q6 `ReleaseBatch(B17)` buggy → 500: `B17` is not `released`, and another batch is.

World errors are not contract violations:

* T-W1 `HeatOven(240)` → 200 with the delegate's `success: false` and message passed through.
  The postcondition (which would be false, since no setpoint was written) is **not** evaluated; a spy on the evaluator confirms this.
* T-W2 the delegate returns HTTP 503 → 502 as today; no postcondition is evaluated, and the async snapshot row is deleted.
* T-W3 the delegate times out (async) → `Timeout` as today; the snapshot row is deleted.

Snapshot cleanup without the process (directly against the database of the integration environment):

* T-R1 Restart: insert an `async_job` row in state `Running` with an expired lease and its snapshot row, as a crashed process would leave them.
  Reading the handle's status triggers the existing recovery → the job is `Failed` and the snapshot row is gone.
* T-R2 Updating `async_job.execution_state` from `Running` to each of `Completed`, `Failed`, `Timeout` and `Canceled` with plain SQL deletes the snapshot row; an update that stays in `Running` (lease renewal) keeps it.
* T-R3 Deleting the `async_job` row deletes the snapshot row (cascade).
* T-R4 Inserting a snapshot for a job that is no longer `Running` inserts nothing.

Contract defects:

* T-D1 writing an Operation whose precondition is invalid JSON → 400 on POST.
* T-D2 writing a precondition that uses `$old.` → 400; one that uses `$cd#id` → 400.
* T-D3 `$ov.unknown#value` → 400 on write.
* T-D4 a contract qualifier with `valueType: xs:int` → 400 on write.
* T-D5 a defective contract inserted directly into the database (bypassing the write validation) → 500 `SMREPO-CONTRACT-INVALID` at invocation.
* T-D6 a `$match` over `$sme.Inventory.Available#value` and `$sme.Inventory.Reserved#value` → 500 `SMREPO-CONTRACT-UNSUPPORTED` on write (section 3.4); the Operation is not stored.

Isolation of the new operands:

* T-I1 `/query/submodels` with `$ov.x#value` → 400.

### 10.3 Integration tests for invariants (`internal/submodelrepository/integration_tests/submodel_invariants_integration_test.go`)

The Submodel `ProductionCell` carries the two invariants of section 7.2 (`Inventory.Reserved >= 0`; every batch has a known status), and a third one for the concurrency test: `$sme.Valve.A#value == "closed"` `$or` `$sme.Valve.B#value == "closed"`.

Creation:

* T-V1 POST of the Submodel → 201.
  The same Submodel with `Inventory.Reserved = -1` → 400 `SMREPO-INVARIANT-VIOLATED`, naming invariant 1; a following GET → 404, and neither a history entry nor an event exists.
* T-V2 PUT that creates the Submodel, with a batch `B19 = "lost"` → 400, naming invariant 2; GET → 404.
* T-V3 POST of a Submodel that violates both invariants → 400 listing invariants 1 **and** 2.

Every write path, table-driven, each with one write that keeps the invariants (→ success) and one that breaks them (→ 400, and a GET shows the state unchanged):

* T-V4 POST, PUT and PATCH of an element; PATCH of an element's value-only representation; PATCH of the Submodel and of its value-only representation; PUT of the Submodel; DELETE of an element (deleting `Inventory.Reserved` breaks invariant 1, because an empty set makes the comparison `false`).
* T-V5 The same write through the AAS Repository superpath `/shells/{aas}/submodels/{sm}/…` → 400.
* T-V6 An AAS environment upload containing a Submodel that violates an invariant → rejected with `SMREPO-INVARIANT-VIOLATED`, and the Submodel is not stored (`internal/aasenvironment/integration_tests`).

Changing the invariants:

* T-V7 PATCH of the Submodel's metadata that adds an invariant which is false on the current state → 400, and the invariant is not stored; one that is true → 200, and later writes are checked against it.
* T-V8 PATCH of the metadata that removes invariant 1 → 200; afterwards, `Inventory.Reserved = -1` is accepted.

Repair:

* T-V9 A violating state inserted directly into the database (`Inventory.Reserved = -5`).
  A write of another element that leaves it violated → 400; a write that sets `Inventory.Reserved = 0` → 200.
  GET of the Submodel → 200 (reads check nothing).

Concurrency:

* T-V10 Write skew (section 7.5): with both valves `closed`, two clients PATCH `Valve.A = "open"` and `Valve.B = "open"` concurrently, 50 times from the same initial state.
  In every round exactly one write succeeds and the other gets 400, and the stored state never has both valves open.

Order of checks and interplay with Operations:

* T-V11 A write with a stale `If-Match` that would also violate an invariant → 412.
* T-V12 A delegate of an Operation writes `Inventory.Reserved = -1` through the API → that write gets 400, and the stored value is unchanged; the delegate's result is passed through as in section 1.1.
* T-V13 A Submodel without invariants behaves exactly as before (regression of the existing write tests).

Defects:

* T-V14 POST of a Submodel with an invariant that uses `$ov`, `$old.`, `$aas` or `$cd`, has `valueType: xs:int` or invalid JSON → 400 `SMREPO-CONTRACT-INVALID`; an invariant qualifier on an element → 400.
* T-V15 A `$match` over two different `$sme` elements → 500 `SMREPO-CONTRACT-UNSUPPORTED`; the Submodel is not stored.
* T-V16 A defective invariant inserted directly into the database; a following element write → 500 `SMREPO-CONTRACT-INVALID`, and the write is rolled back.

Access rules (`internal/submodelrepository/security_tests`):

* T-V17 A caller who may write `Inventory.Available` but may not read `Inventory.Reserved` or the Submodel's qualifiers.
  With `Inventory.Reserved = -1` stored past the service, the caller's write → 400 naming the invariant by index only, without its expression.
  With a valid state, the caller's write → 200: the invariant over the hidden element holds, although the caller's view of it would be the empty set.

### 10.4 Unit tests (`internal/submodelrepository/contracts`, `internal/common/conditional`)

* T-U1 Parsing and recognition by semantic ID (`type` alone does not make a contract; several contracts per Operation; their order is kept).
  A `type` without the prefix of its kind, with the prefix of another kind, or shared with another qualifier of the element is a defect.
* T-U2 Operand collection and the root restrictions of 3.4, table-driven, including the rejection of a `$match` over several `$sme` elements (and its acceptance over one element, over `$old.$sme`, and for `$and`).
* T-U3 Step 1 (sections 3.8.2–3.8.4), with the examples of those sections as test cases: matches with positions, empty sets, cross products, `$match` with shared positions (and the counter-example that independent positions would accept), `$not` over a list, the comparison limit, folding to constants and residuals.
* T-U4 Anchors (3.2): longest wildcard-free prefix, merging of nested anchors, `$sme` without a path, `$sm`, `$aas`, `$old.$ov`.
  The resolver gives the same items for an element as for its serialized and deserialized snapshot, including a `SubmodelElementList` of collections.
* T-U5 Typing of bound values (3.7): for each XSD type, a contract and the equivalent `/query` filter on the same data give the same result.
* T-U6 `$ov` visibility per variable kind and phase (the table in 3.1).
* T-U7 The in-memory snapshot store, and the Postgres store with `sqlmock` (goqu SQL shape of the guarded insert; no application-side delete).
* T-U8 Mapping of outcomes to status codes and error codes (section 5).
* T-U9 Structured operation variables (3.1): `$ov` navigates collections, lists and multi-language properties of argument values like `$sme`, `$ov` without a path ranges over all of them, `#value` of a collection matches nothing, and `$old.$ov` over a structured value survives the snapshot round trip with the same wildcard positions.
* T-U10 Invariant parsing and validation (7.2, 7.3): recognition by semantic ID on the Submodel, rejection on elements, the root table of 7.3, table-driven.
* T-U11 `CommitTransaction` with `sqlmock` (7.4): the order `FlushTx` → invariant lookup → evaluation → `COMMIT`; `ROLLBACK` and `400` on a violated invariant; no evaluation query for a Submodel without invariants and for a deleted Submodel; one lookup for several changed Submodels; the refusal without a registered check; `CommitError` keeps the error type.
* T-U12 The invariant evaluation query is restricted to the Submodel and carries no access-rule filter, even if the context has one (goqu SQL shape).

## 11. Open questions

1. Namespace of the semantic IDs (section 2.1).
2. Should `$cd`, `$aasdesc`, `$smdesc` and `$bd` be allowed too?
   They would mean "some concept description / descriptor in the database …", which needs a shared database or a request to another service.
3. Should the service additionally store the submodel's revision (ETag) in the snapshot and report "state was modified concurrently" instead of a postcondition violation when another writer changed the submodel during delegation?
   It cannot distinguish the delegate's own writes, so this would be a heuristic.
4. Should `$match` correlate an `$old.` wildcard with the current one, e.g. `$old.$sme.Batches[]` and `$sme.Batches[]` bound to the same position?
   Then "the batch that was `ready` is now `released`" could be written directly.
   Positions can shift when the delegate inserts or removes items, so correlating by position could be misleading; as in the Query Language, the two are independent for now.
5. Should contract checking be switchable, like assertion monitoring in Eiffel?
   Proposed: a config switch `contracts.enabled` (default `true`), e.g. to measure the overhead in benchmarks.
6. Should a `$match` over several `$sme` elements be supported once the Query Language translator correlates such a `$match` through the shared wildcard positions?
   Today the translator binds all conditions of a `$match` to one element row, so `$sme.Batches[].id#value` and `$sme.Batches[].status#value` in one `$match` are always false, also in `/query` and ABAC rules (to be reported upstream).
   Contracts refuse such a `$match` with `500 SMREPO-CONTRACT-UNSUPPORTED` (section 3.4); the refusal can be lifted when the translator is fixed.
7. Should the service offer a way to find Submodels whose stored state violates their invariants, e.g. after a direct database import?
   Today such a state is only found at its next write (section 7.4).
8. Should elements carry invariants of their own, with `$sme` paths relative to the element?
   Today an invariant qualifier on an element is rejected (section 7.2); an element-level invariant can be written on the Submodel with the element's full path.

# Contracts: Python Examples

Each script creates its own submodel from scratch with [aas-client3.2](https://pypi.org/project/aas-client3.2/).
It exercises the submodel with valid and invalid requests, prints what the server answered, and deletes the submodel again.
The scripts can be run in any order and repeated.

The contracts and the submodels are written out in full in each script, as `aas_types` objects with the expressions of the AAS Query Language as JSON.
Copy them to write your own scenarios.

## Start the server

The quickest way is the Docker Compose file in this folder.
It builds the server from this repository and starts it with its database:

```bash
docker compose up --build -d
export BASYX_EXAMPLE_DELEGATE_HOST=host.docker.internal
```

To run the server yourself instead, follow the steps in the [top-level README](../../README.md).

## Set up Python

Python 3.10 or newer:

```bash
python3 -m venv venv
venv/bin/pip install -r requirements.txt
```

## Run

```bash
venv/bin/python operation_01_drive_set_target_speed.py
```

Or all of them:

```bash
for script in operation_*.py invariant_*.py; do venv/bin/python "$script"; done
```

| Environment variable            | Default                 | Meaning                                                                   |
|---------------------------------|-------------------------|---------------------------------------------------------------------------|
| `BASYX_SUBMODEL_REPOSITORY_URL` | `http://localhost:5004` | Where the server listens (Submodel Repository or AAS Environment)         |
| `BASYX_EXAMPLE_DELEGATE_HOST`   | `127.0.0.1`             | Host under which the server reaches the delegates that the scripts start |

The operations are implemented by *delegates*.
Each script starts a small HTTP server in its own process, and the operation's `invocationDelegation` qualifier points to it.
The server must therefore be able to reach the script, and the script's host must be in `SMREPO_DELEGATION_TRUSTED_HOSTS` of the server.
If the server runs in Docker, set `BASYX_EXAMPLE_DELEGATE_HOST=host.docker.internal`; the Docker Compose file already trusts it.

Every delegate has a *buggy* mode that the scripts switch on at the end.
It shows how a postcondition catches a defective implementation.

## Operations: pre- and postconditions

| Script                                       | Real-world scenario                         | Shows                                                                                          |
|----------------------------------------------|---------------------------------------------|------------------------------------------------------------------------------------------------|
| `operation_01_drive_set_target_speed.py`     | Spindle drive of a milling machine          | Preconditions over arguments and the submodel (400); a unit mix-up caught by a postcondition (500) |
| `operation_02_warehouse_reserve_material.py` | Material reservation in a warehouse         | `$old.`: comparing with the state at the time of the call; a missing argument                  |
| `operation_03_production_start_job.py`       | Starting a job on a production cell         | Wildcards over a list (`SupportedProducts[]`); several violations reported at once             |
| `operation_04_quality_release_batch.py`      | Releasing a batch after quality inspection  | `$match`: several conditions on the *same* element                                             |
| `operation_05_bakery_adapt_recipe.py`        | Adapting a baking recipe to an oven         | Structured in-output arguments (collections, lists, multi-language properties); `$old.$ov`     |
| `operation_06_oven_world_error.py`           | Heating an oven whose door is open          | A failure in the physical world is not a contract violation                                    |
| `operation_07_async_reserve_material.py`     | Material reservation that takes a while     | Asynchronous invocation: preconditions answer at once, postconditions fail the job             |
| `operation_08_defective_contracts.py`        | Conveyor belt with badly modelled contracts | Contracts are validated on write (400), and current server limitations (500)                   |

## Submodels: invariants

| Script                                       | Real-world scenario                           | Shows                                                                                       |
|----------------------------------------------|-----------------------------------------------|---------------------------------------------------------------------------------------------|
| `invariant_01_stock_never_negative.py`       | Stock levels of a warehouse                   | Every write endpoint is checked, including the creation; a refused write leaves no trace    |
| `invariant_02_no_lost_batches.py`            | Batch tracking of a production line           | Universal statements: `$not` of `$match`                                                    |
| `invariant_03_safety_valves_write_skew.py`   | Two redundant shut-off valves of a gas supply | Concurrent writes that are fine on their own but not together (write skew)                  |
| `invariant_04_changing_invariants.py`        | Coolant temperature of a machine tool         | Adding and relaxing invariants; defective invariants                                        |
| `invariant_05_delegate_breaks_invariant.py`  | Shipping finished goods                       | An operation's delegate is refused by the invariant; then the missing precondition is added |

`common.py` holds what the scripts share: the connection, the delegate server, the invocation and the printing of the outcomes.

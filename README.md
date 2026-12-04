# BaSyx Go Components by Contracts

This is a research fork of [Eclipse BaSyx Go Components](https://github.com/eclipse-basyx/basyx-go-components).
It adds Design-by-Contract to the Submodel Repository of the Asset Administration Shell (AAS):

* **Preconditions** of an `Operation` are checked before the server delegates the invocation.
  A violation is the caller's fault: `400 Bad Request`, and the operation is not run.
* **Postconditions** of an `Operation` are checked after a successful invocation.
  A violation is a bug of the implementation: `500 Internal Server Error`.
* **Invariants** of a `Submodel` are checked in the transaction of every write of the submodel.
  A write after which an invariant would be false is rolled back: `400 Bad Request`.

The contracts are qualifiers whose values are expressions of the AAS Query Language.
The language is extended with `$ov` (the arguments of the operation) and `$old.` (the state at the time of the call).
[DESIGN.md](DESIGN.md) specifies the contracts completely.
The [examples](examples/BaSyxContractsPythonExample/README.md) show them in action.

## Quick start

One Docker Compose file builds the server from this repository and starts it together with its database:

```bash
cd examples/BaSyxContractsPythonExample
docker compose up --build -d
```

The Submodel Repository then listens on <http://localhost:5004>.
Section [Docker Compose](#docker-compose) at the end describes it in detail.
The sections before it show the individual steps, for when you want to change and run the server yourself.

## Prerequisites

* Go 1.27.4 or newer
* Docker, for the PostgreSQL database
* Python 3.10 or newer, for the examples

## 1. Start the database

```bash
docker run -d --name basyx-contracts-db \
  -e POSTGRES_USER=postgres \
  -e POSTGRES_PASSWORD=postgres \
  -e POSTGRES_DB=basyx \
  -p 127.0.0.1:5432:5432 \
  postgres:18 -c jit=off
```

Keep `-c jit=off`.
With JIT compilation, PostgreSQL spends about a second compiling every read of a submodel element, which makes every request slow.

Check that the database is up:

```bash
docker exec basyx-contracts-db pg_isready -U postgres -d basyx
```

Stop and start it later with `docker stop basyx-contracts-db` and `docker start basyx-contracts-db`.
To throw all data away, remove it with `docker rm -f basyx-contracts-db` and start over.

## 2. Compile

From the root of the repository:

```bash
go build -o bin/ ./cmd/basyxconfigurationservice ./cmd/submodelrepositoryservice ./cmd/aasenvironmentservice
```

This produces three programs in `bin/`:

| Program                     | Purpose                                                                                                   |
|-----------------------------|-----------------------------------------------------------------------------------------------------------|
| `basyxconfigurationservice` | Creates the database schema and applies its patches, then exits                                           |
| `submodelrepositoryservice` | The Submodel Repository, with the contracts                                                               |
| `aasenvironmentservice`     | Optional: AAS Repository, Submodel Repository and more in one server, with an MCP endpoint for AI agents |

## 3. Initialize the database schema

```bash
POSTGRES_HOST=localhost POSTGRES_PORT=5432 \
POSTGRES_USER=postgres POSTGRES_PASSWORD=postgres POSTGRES_DBNAME=basyx \
bin/basyxconfigurationservice \
  -databaseSchema database/base.sql \
  -customPatchPath database/patches
```

It ends with `BaSyx configuration completed successfully`.
It is safe to run it again: it only applies the patches that are missing.
Run it again after pulling changes that add a patch under `database/patches/`.

## 4. Start the server

```bash
SMREPO_DELEGATION_TRUSTED_HOSTS='127.0.0.1:*,localhost:*' \
bin/submodelrepositoryservice -config cmd/submodelrepositoryservice/config.yaml
```

The server listens on <http://localhost:5004>.
Check it:

```bash
curl http://localhost:5004/submodels
```

The Swagger UI is at <http://localhost:5004/swagger>.
The OpenAPI specification is at <http://localhost:5004/api-docs/openapi.yaml>.

### Connect the server to the database

The connection is configured in `cmd/submodelrepositoryservice/config.yaml`, section `postgres`.
Its defaults (`localhost:5432`, user `postgres`, password `postgres`, database `basyx`) match the container of step 1.

Every setting can be overridden with an environment variable: the path in upper case, with `_` for `.`.
For example, to use another database:

```bash
POSTGRES_HOST=db.example.com POSTGRES_PORT=5432 \
POSTGRES_USER=alice POSTGRES_PASSWORD=secret POSTGRES_DBNAME=experiments \
SMREPO_DELEGATION_TRUSTED_HOSTS='127.0.0.1:*' \
bin/submodelrepositoryservice -config cmd/submodelrepositoryservice/config.yaml
```

Initialize every new database with step 3 first, using the same variables.

Settings that matter for experiments:

| Setting                            | Environment variable               | Default | Meaning                                                                                                |
|------------------------------------|------------------------------------|---------|--------------------------------------------------------------------------------------------------------|
| `server.port`                      | `SERVER_PORT`                      | `5004`  | Port of the server                                                                                     |
| `contracts.enabled`                | `CONTRACTS_ENABLED`                | `true`  | Check pre- and postconditions and invariants                                                           |
| `contracts.maxExpandedComparisons` | `CONTRACTS_MAXEXPANDEDCOMPARISONS` | `10000` | Upper bound on the comparisons when wildcards over lists are expanded                                  |
| `logging.level`                    | `LOGGING_LEVEL`                    | `info`  | `debug` logs more                                                                                      |
| –                                  | `SMREPO_DELEGATION_TRUSTED_HOSTS`  | empty   | Comma-separated `host:port` (port may be `*`) to which operations may be delegated; empty means none |

### Delegated operations

The server does not implement operations itself.
It forwards every invocation to the URL in the operation's qualifier of type `invocationDelegation`.
It posts the input and in-output arguments as a JSON array of `OperationVariable`s.
It expects an `OperationResult`, or an array of output `OperationVariable`s, back.
For security, it only calls hosts listed in `SMREPO_DELEGATION_TRUSTED_HOSTS`.
The examples start such delegates on `127.0.0.1`.

## 5. Run the examples

```bash
cd examples/BaSyxContractsPythonExample
python3 -m venv venv
venv/bin/pip install -r requirements.txt
venv/bin/python operation_01_drive_set_target_speed.py
```

Thirteen scripts cover operations with valid and invalid arguments, buggy implementations, asynchronous invocations and invariants of submodels.
See [their README](examples/BaSyxContractsPythonExample/README.md).

## Experiments with AI agents

The AAS Environment serves the same Submodel Repository, with the same contracts.
It also serves an [MCP endpoint](docu/mcp/README.md), through which agents such as Claude Code or Codex read and change the submodels:

```bash
SERVER_PORT=8081 \
POSTGRES_USER=postgres POSTGRES_PASSWORD=postgres POSTGRES_DBNAME=basyx \
MCP_ENABLED=true MCP_WRITESENABLED=true \
SMREPO_DELEGATION_TRUSTED_HOSTS='127.0.0.1:*,localhost:*' \
bin/aasenvironmentservice -config cmd/aasenvironmentservice/config.yaml
```

```bash
claude mcp add --transport http basyx http://localhost:8081/mcp
```

The REST API is on the same port, so the examples run against it as well:

```bash
BASYX_SUBMODEL_REPOSITORY_URL=http://localhost:8081 venv/bin/python invariant_01_stock_never_negative.py
```

A write of an agent that violates an invariant fails with a tool error that names the invariant.
For example: `MCP-DISPATCH-HTTP400: Bad Request: SMREPO-INVARIANT-VIOLATED Invariant 1 'Inv_ReservedNotNegative' of Submodel '…' violated: …`.
The MCP endpoint has no tool to invoke operations; the agent can call them over the REST API.

The endpoint has no authentication and allows writes.
Run it only on your own machine.

## Error codes

| Situation                                 | HTTP | Code                           |
|-------------------------------------------|------|--------------------------------|
| A precondition is false                   | 400  | `SMREPO-CONTRACT-PREVIOLATED`  |
| A postcondition is false                  | 500  | `SMREPO-CONTRACT-POSTVIOLATED` |
| An invariant is false after a write       | 400  | `SMREPO-INVARIANT-VIOLATED`    |
| A contract is malformed (on write)        | 400  | `SMREPO-CONTRACT-INVALID`      |
| A contract is valid but not supported yet | 500  | `SMREPO-CONTRACT-UNSUPPORTED`  |

The code is at the start of the message text in the `Result` body.
[DESIGN.md](DESIGN.md), sections 5 and 7.7, lists all of them.

## Where the code is

| Path                                                             | Content                                                       |
|------------------------------------------------------------------|---------------------------------------------------------------|
| `internal/submodelrepository/contracts/`                         | Parsing, validation and evaluation of contracts and invariants |
| `internal/submodelrepository/api/operation_contracts.go`         | Checks around the delegation of an invocation                 |
| `internal/submodelrepository/api/operation_delegation.go`        | The delegation itself                                          |
| `internal/submodelrepository/persistence/submodel_invariants.go` | Invariant check in the write transaction                      |
| `internal/common/conditional/commit_checks.go`                   | Hook that runs the invariant check before every commit        |
| `internal/common/model/grammar/`                                 | The AAS Query Language and its translation to SQL             |
| `database/patches/`                                              | Schema changes                                                |

## Tests

Unit tests:

```bash
go test ./internal/submodelrepository/contracts/... ./internal/common \
  ./internal/common/conditional/... ./internal/common/model/grammar/...
```

Integration tests start their own database and servers with Docker Compose and take several minutes:

```bash
go clean -testcache
go test -v ./internal/submodelrepository/integration_tests
```

The contracts are tested in `operation_contracts_integration_test.go` and `submodel_invariants_integration_test.go`.

## Docker Compose

[`examples/BaSyxContractsPythonExample/docker-compose.yml`](examples/BaSyxContractsPythonExample/docker-compose.yml) does steps 1 to 4 in one go.
It builds the images from your working copy, so it always runs your current code.

```bash
cd examples/BaSyxContractsPythonExample
docker compose up --build -d
```

It starts:

| Service               | Address                 | Purpose                                                      |
|-----------------------|-------------------------|--------------------------------------------------------------|
| `db`                  | `localhost:5432`        | PostgreSQL with `jit=off`; user, password and database as in step 1 |
| `basyx_configuration` | –                       | Initializes the schema, then exits                           |
| `submodel_repository` | <http://localhost:5004> | The Submodel Repository                                      |
| `aas_environment`     | <http://localhost:8081> | Only with `--profile mcp`: the AAS Environment with MCP       |

To include the AAS Environment with its MCP endpoint:

```bash
docker compose --profile mcp up --build -d
```

The servers run in containers, while the example scripts and their delegates run on your machine.
The containers reach your machine as `host.docker.internal`, so tell the scripts to announce their delegates under that name:

```bash
export BASYX_EXAMPLE_DELEGATE_HOST=host.docker.internal
venv/bin/python operation_01_drive_set_target_speed.py
```

If a local PostgreSQL already uses port 5432, start with `BASYX_EXAMPLE_DB_PORT=55432 docker compose up --build -d`.

Useful commands:

| Command                                        | Effect                                                   |
|------------------------------------------------|----------------------------------------------------------|
| `docker compose logs -f submodel_repository`   | Follow the server log                                    |
| `docker compose up --build -d`                 | Rebuild and restart after you changed the code           |
| `docker compose --profile mcp down`            | Stop everything, keep the data                           |
| `docker compose --profile mcp down -v`         | Stop everything and delete the data                      |

## Known issues

* See [DESIGN.md](DESIGN.md), sections 9 and 11, for the known limitations and open questions.

## License

MIT, see [LICENSE](LICENSE).

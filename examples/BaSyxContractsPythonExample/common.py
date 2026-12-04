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
Share the building blocks of the example scripts.

* :py:func:`connect` -- the connection to the Submodel Repository,
* :py:class:`Delegate` -- a small HTTP server in this process which implements
  the operations, the same way a real device or MES would, and
* :py:func:`attempt` -- runs one request and prints what the server answered.
"""

import contextlib
import http.server
import json
import os
import threading
import time
import uuid
from typing import Any, Callable, Dict, Iterator, List, Mapping, Optional, Sequence

import aas_core3_2.jsonization as aas_jsonization
import aas_core3_2.types as aas_types
import requests
from aas_client3_2 import errors, requests_transport, submodel_repository
from aas_client3_2 import http as aas_http

#: Where the Submodel Repository listens
BASE_URL = os.environ.get("BASYX_SUBMODEL_REPOSITORY_URL", "http://localhost:5004")

#: Host under which the Submodel Repository reaches the delegates of this process.
#: It must be listed in ``SMREPO_DELEGATION_TRUSTED_HOSTS`` of the server.
DELEGATE_HOST = os.environ.get("BASYX_EXAMPLE_DELEGATE_HOST", "127.0.0.1")


def connect() -> aas_http.Server:
    """Connect to the Submodel Repository; every thread needs its own connection."""
    return aas_http.Server(
        transport=requests_transport.RequestsTransport(requests.Session()),
        base_url=BASE_URL,
    )


def unique_id(name: str) -> str:
    """Make a submodel identifier, unique per run, so that the scripts can be re-run."""
    return f"urn:example:sm:{name}:{uuid.uuid4().hex[:8]}"


# region Delegate

#: Implementation of one operation: it receives the input and in-output arguments
#: by their ID-shorts and returns the body of the response
Handler = Callable[[Mapping[str, aas_types.SubmodelElement]], Any]


def completed(
    outputs: Sequence[aas_types.SubmodelElement] = (),
    inoutputs: Sequence[aas_types.SubmodelElement] = (),
) -> Dict[str, Any]:
    """Report a successful run of the operation with its output arguments."""
    return {
        "executionState": "Completed",
        "success": True,
        "outputArguments": [
            aas_jsonization.to_jsonable(aas_types.OperationVariable(value=value))
            for value in outputs
        ],
        "inoutputArguments": [
            aas_jsonization.to_jsonable(aas_types.OperationVariable(value=value))
            for value in inoutputs
        ],
    }


def failed(text: str) -> Dict[str, Any]:
    """Report that the operation ran correctly but could not achieve its goal."""
    return {
        "executionState": "Failed",
        "success": False,
        "messages": [{"messageType": "Error", "text": text}],
    }


class Delegate:
    """
    Implement operations in a background HTTP server.

    The Submodel Repository posts the input and in-output arguments as a JSON
    array of operation variables to ``<url>/<operation>``, and expects an operation
    result back.

    Set :py:attr:`buggy` to make the handlers behave as a defective implementation,
    to see the postconditions catch it.
    """

    def __init__(self) -> None:
        self.handlers: Dict[str, Handler] = {}
        self.buggy = False
        self.calls = 0

        delegate = self

        class RequestHandler(http.server.BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802
                body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
                received = {
                    str(variable.value.id_short): variable.value
                    for variable in (
                        aas_jsonization.operation_variable_from_jsonable(jsonable)
                        for jsonable in json.loads(body or b"[]")
                    )
                }
                delegate.calls += 1
                handler = delegate.handlers[self.path.strip("/")]
                response = json.dumps(handler(received)).encode("utf-8")

                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(response)))
                self.end_headers()
                self.wfile.write(response)

            def log_message(self, *_: Any) -> None:
                pass

        self._server = http.server.ThreadingHTTPServer(("0.0.0.0", 0), RequestHandler)
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()

    def url(self, operation_name: str) -> str:
        """Give the URL under which the server reaches :paramref:`operation_name`."""
        return (
            f"http://{DELEGATE_HOST}:{self._server.server_address[1]}/{operation_name}"
        )

    def implement(self, operation_name: str, handler: Handler) -> str:
        """Register :paramref:`handler` and return the URL for the delegation qualifier."""
        self.handlers[operation_name] = handler
        return self.url(operation_name)

    def close(self) -> None:
        """Stop the server."""
        self._server.shutdown()
        self._server.server_close()


# endregion

# region Reporting


def number(element: aas_types.SubmodelElement) -> float:
    """Read the value of a numeric property argument."""
    assert isinstance(element, aas_types.Property) and element.value is not None
    return float(element.value)


def text(element: aas_types.SubmodelElement) -> str:
    """Read the value of a string property argument."""
    assert isinstance(element, aas_types.Property)
    return element.value or ""


def heading(title: str) -> None:
    """Print a section heading."""
    print()
    print(f"=== {title} ===")


def _describe_arguments(
    label: str, arguments_: Optional[Sequence[aas_types.OperationVariable]]
) -> List[str]:
    lines = []
    for variable in arguments_ or []:
        value = variable.value
        shown = (
            value.value
            if isinstance(value, aas_types.Property)
            else f"<{type(value).__name__}>"
        )
        lines.append(f"    {label} {value.id_short} = {shown}")
    return lines


def _describe(result: Any) -> List[str]:
    if isinstance(result, aas_types.OperationResult):
        lines = [
            f"    executionState = {result.execution_state.value if result.execution_state else None}, "
            f"success = {result.success}"
        ]
        lines += _describe_arguments("output", result.output_arguments)
        lines += _describe_arguments("inoutput", result.inoutput_arguments)
        for message in result.messages or []:
            lines.append(f"    message: {message.text}")
        return lines

    if result is None:
        return []

    if isinstance(result, aas_types.Referable):
        return [f"    stored {type(result).__name__} {result.id_short}"]

    return [f"    {result}"]


def attempt(description: str, action: Callable[[], Any]) -> Optional[int]:
    """
    Run :paramref:`action`, and print whether the server accepted or refused it.

    :returns: None if the server accepted the request, else the HTTP status code
    """
    print(f"\n--> {description}")
    try:
        result = action()
    except errors.HttpError as error:
        print(f"    REFUSED with HTTP {error.response.status_code}")
        messages = error.result.messages if error.result is not None else None
        for message in messages or []:
            print(f"    {message.text}")
        if not messages:
            print(f"    {error.response.body[:500]!r}")
        return error.response.status_code

    print("    ACCEPTED")
    for line in _describe(result):
        print(line)
    return None


def invoke(
    server: aas_http.Server,
    submodel_id: str,
    operation_name: str,
    *,
    inputs: Sequence[aas_types.SubmodelElement] = (),
    inoutputs: Sequence[aas_types.SubmodelElement] = (),
) -> aas_types.OperationResult:
    """Invoke the operation synchronously."""
    return submodel_repository.invoke_operation(
        server,
        submodel_id,
        operation_name,
        aas_types.OperationRequest(
            input_arguments=[
                aas_types.OperationVariable(value=value) for value in inputs
            ]
            or None,
            inoutput_arguments=[
                aas_types.OperationVariable(value=value) for value in inoutputs
            ]
            or None,
            client_timeout_duration="PT30S",
        ),
    )


def wait_for_async_result(
    server: aas_http.Server,
    submodel_id: str,
    operation_name: str,
    handle: aas_types.OperationHandle,
) -> aas_types.OperationResult:
    """Poll the asynchronous invocation until it is finished and return its result."""
    last_state = None
    while True:
        status = submodel_repository.get_operation_async_status(
            server, submodel_id, operation_name, handle.handle_id
        )
        if status.execution_state != last_state:
            print(f"    status: {status.execution_state.value}")
            last_state = status.execution_state
        if status.execution_state not in (
            aas_types.ExecutionState.INITIATED,
            aas_types.ExecutionState.RUNNING,
        ):
            break
        time.sleep(0.5)

    return submodel_repository.get_operation_async_result(
        server, submodel_id, operation_name, handle.handle_id
    )


@contextlib.contextmanager
def temporary_submodel(server: aas_http.Server, submodel_id: str) -> Iterator[str]:
    """Delete the submodel :paramref:`submodel_id`, if it exists, at the end."""
    try:
        yield submodel_id
    finally:
        with contextlib.suppress(errors.NotFound):
            submodel_repository.delete_submodel_by_id(server, submodel_id)


# endregion

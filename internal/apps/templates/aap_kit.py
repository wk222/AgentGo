"""aap_kit - the AgentGo process-app protocol (aap/1), standard library only.

A process app is a local program that exposes an HTTP interface so an agent can call it. The agent
only writes the handlers; everything an agent-callable service must get right is done here:

  GET  /api/ping           liveness
  GET  /api/discover       what the app can do: actions, fields, examples, risk
  POST /api/<action>       one declared action; body is a JSON object

Rules the kit enforces for every action, so a handler cannot forget them:

  * Every problem with a request is reported at once, each with a field path and a code, so the
    caller fixes the call in one round instead of one error per round.
  * A field the action does not declare is refused (unknown_field): a typo must not be silently
    ignored.
  * "dry_run": true runs the handler with ctx.dry_run set. A handler must change nothing then; it
    returns what WOULD happen. Dry runs are never stored for idempotency.
  * A mutating action requires an "id". The first real call with an id runs the handler; the same id
    with the same body replays the stored answer (replayed: true) without running it again; the same
    id with a different body is a conflict (409), never a second send.
  * Every call - dry run, rejected or real - appends one line to audit.jsonl.
  * The server listens on 127.0.0.1 only.
"""
import json
import os
import re
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PROTOCOL = "aap/1"
MAX_BODY = 1 << 20
RESERVED = ("id", "dry_run")
_TYPES = {
    "string": str,
    "integer": int,
    "number": (int, float),
    "boolean": bool,
    "array": list,
    "object": dict,
}


def field(type_, required=False, description="", enum=None, min_length=None, max_length=None,
          minimum=None, maximum=None, pattern=None, items=None):
    """Describe one request field. type_ is string|integer|number|boolean|array|object."""
    if type_ not in _TYPES:
        raise ValueError("unknown field type %r" % (type_,))
    spec = {"type": type_, "required": bool(required), "description": description}
    for key, value in (("enum", enum), ("min_length", min_length), ("max_length", max_length),
                       ("minimum", minimum), ("maximum", maximum), ("pattern", pattern),
                       ("items", items)):
        if value is not None:
            spec[key] = value
    return spec


class Context(object):
    """What a handler gets besides the request: dry_run, the idempotency id and a data folder."""

    def __init__(self, app, action, rid, dry_run):
        self.app = app
        self.action = action
        self.id = rid
        self.dry_run = dry_run
        self.data_dir = app.data_dir

    def log(self, message):
        sys.stderr.write("[%s] %s\n" % (self.action, message))
        sys.stderr.flush()


class Rejected(Exception):
    """Raise from a handler to refuse the request with field-level errors (HTTP 400)."""

    def __init__(self, errors):
        Exception.__init__(self, "rejected")
        self.errors = errors if isinstance(errors, list) else [errors]


def error(path, code, message, **extra):
    item = {"path": path, "code": code, "message": message}
    item.update(extra)
    return item


class App(object):
    def __init__(self, name, description="", version="0.1.0", extra_discover=None, data_dir=None, port=0):
        self.name = name
        self.description = description
        self.version = version
        self.default_port = port  # used when the PORT environment variable is not set
        self.extra_discover = extra_discover  # callable returning a dict merged into /api/discover
        self.base_dir = os.path.dirname(os.path.abspath(sys.argv[0] if sys.argv and sys.argv[0] else __file__))
        self.data_dir = data_dir or os.path.join(self.base_dir, "data")
        self.actions = {}
        self._lock = threading.Lock()
        self._idem = None

    # ---- declaration -------------------------------------------------------------------------

    def action(self, name, description="", mutating=False, read_only=None, risk=None, fields=None,
               example=None):
        """Register a handler: handler(req: dict, ctx: Context) -> dict (JSON-serialisable)."""
        if not re.match(r"^[a-z][a-z0-9_]{0,40}$", name):
            raise ValueError("action name %r must be lower_snake_case" % (name,))
        if read_only is None:
            read_only = not mutating
        if mutating and read_only:
            raise ValueError("action %r cannot be both mutating and read_only" % (name,))
        if mutating and risk in (None, "low"):
            risk = "medium"  # a mutating action is never low risk
        risk = risk or "low"
        if risk not in ("low", "medium", "high", "critical"):
            raise ValueError("risk must be low, medium, high or critical")
        for key in (fields or {}):
            if key in RESERVED:
                raise ValueError("field %r is reserved by the protocol" % (key,))

        def register(handler):
            self.actions[name] = {
                "name": name, "description": description, "mutating": bool(mutating),
                "read_only": bool(read_only), "risk": risk, "fields": dict(fields or {}),
                "example": example, "handler": handler,
            }
            return handler
        return register

    def describe(self):
        actions = []
        for spec in self.actions.values():
            item = {k: spec[k] for k in ("name", "description", "mutating", "read_only", "risk", "fields")}
            item.update({"method": "POST", "path": "/api/" + spec["name"], "dry_run": True,
                         "idempotent_by": "id" if spec["mutating"] else None})
            if spec["example"] is not None:
                item["example"] = spec["example"]
            actions.append(item)
        out = {"app": self.name, "description": self.description, "version": self.version,
               "protocol": PROTOCOL, "actions": actions}
        if self.extra_discover:
            out.update(self.extra_discover())
        return out

    def declaration(self, base_url, command=None):
        """The agentgo-app.json for this app, derived from the registered actions."""
        decl = {"schema_version": 1, "name": self.name, "description": self.description,
                "kind": "process", "base_url": base_url, "discover": "/api/discover",
                "health": "/api/ping", "actions": []}
        if command:
            decl["start"] = {"command": command}
        for spec in self.actions.values():
            item = {"name": spec["name"], "method": "POST", "path": "/api/" + spec["name"],
                    "description": spec["description"], "risk": spec["risk"]}
            if spec["mutating"]:
                item["mutating"] = True
                item["dry_run_param"] = "dry_run"
            else:
                item["read_only"] = True
            decl["actions"].append(item)
        return decl

    def sync_declaration(self, path=None):
        """Rewrite agentgo-app.json from the registered actions, keeping what the code cannot know
        (base_url, start, timeouts). The declaration is derived from the handlers, never typed twice."""
        path = path or os.path.join(self.base_dir, "agentgo-app.json")
        try:
            with open(path, "r", encoding="utf-8") as fh:
                current = json.load(fh)
        except Exception:
            current = {}
        fresh = self.declaration(current.get("base_url") or "http://127.0.0.1:%d" % (self.default_port or 0))
        merged = dict(current)
        for key in ("schema_version", "name", "description", "kind", "discover", "health", "actions"):
            merged[key] = fresh[key]
        merged.setdefault("base_url", fresh["base_url"])
        with open(path, "w", encoding="utf-8") as fh:
            json.dump(merged, fh, ensure_ascii=False, indent=2)
            fh.write("\n")
        return merged

    # ---- validation --------------------------------------------------------------------------

    @staticmethod
    def _check_field(path, spec, value, errors):
        want = _TYPES[spec["type"]]
        ok = isinstance(value, want)
        if spec["type"] in ("integer", "number") and isinstance(value, bool):
            ok = False
        if not ok:
            errors.append(error(path, "wrong_type", "must be %s" % spec["type"], expected=spec["type"]))
            return
        if "enum" in spec and value not in spec["enum"]:
            errors.append(error(path, "not_allowed", "must be one of the allowed values", allowed=spec["enum"]))
        if spec["type"] == "string":
            if "min_length" in spec and len(value) < spec["min_length"]:
                errors.append(error(path, "too_short", "at least %d characters" % spec["min_length"]))
            if "max_length" in spec and len(value) > spec["max_length"]:
                errors.append(error(path, "too_long", "at most %d characters" % spec["max_length"]))
            if "pattern" in spec and not re.search(spec["pattern"], value):
                errors.append(error(path, "bad_format", "does not match %s" % spec["pattern"]))
        if spec["type"] in ("integer", "number"):
            if "minimum" in spec and value < spec["minimum"]:
                errors.append(error(path, "too_small", "at least %s" % spec["minimum"]))
            if "maximum" in spec and value > spec["maximum"]:
                errors.append(error(path, "too_large", "at most %s" % spec["maximum"]))
        if spec["type"] == "array" and "items" in spec:
            inner = {"type": spec["items"], "required": True}
            for i, item in enumerate(value):
                self._check_field("%s[%d]" % (path, i), inner, item, errors)

    def validate(self, spec, body):
        errors = []
        if not isinstance(body, dict):
            return [error("$", "wrong_type", "the body must be a JSON object")]
        for key in body:
            if key not in spec["fields"] and key not in RESERVED:
                errors.append(error(key, "unknown_field", "this action has no field %r" % key,
                                    known=sorted(list(spec["fields"]) + list(RESERVED))))
        for key, fspec in spec["fields"].items():
            if key not in body:
                if fspec.get("required"):
                    errors.append(error(key, "required", "this field is required"))
                continue
            self._check_field(key, fspec, body[key], errors)
        rid = body.get("id")
        if "id" in body and (not isinstance(rid, str) or not rid.strip() or len(rid) > 128):
            errors.append(error("id", "bad_id", "id must be a non-empty string of at most 128 characters"))
        if spec["mutating"] and "id" not in body:
            errors.append(error("id", "required", "a mutating action needs an id so a retry cannot repeat it"))
        if "dry_run" in body and not isinstance(body["dry_run"], bool):
            errors.append(error("dry_run", "wrong_type", "dry_run must be true or false"))
        return errors

    # ---- state -------------------------------------------------------------------------------

    def _idem_path(self):
        return os.path.join(self.data_dir, "idempotency.json")

    def _load_idem(self):
        if self._idem is None:
            try:
                with open(self._idem_path(), "r", encoding="utf-8") as fh:
                    self._idem = json.load(fh)
            except Exception:
                self._idem = {}
        return self._idem

    def _save_idem(self):
        os.makedirs(self.data_dir, exist_ok=True)
        tmp = self._idem_path() + ".tmp"
        with open(tmp, "w", encoding="utf-8") as fh:
            json.dump(self._idem, fh, ensure_ascii=False)
        os.replace(tmp, self._idem_path())

    def audit(self, line):
        os.makedirs(self.data_dir, exist_ok=True)
        line["ts"] = time.strftime("%Y-%m-%dT%H:%M:%S")
        with open(os.path.join(self.data_dir, "audit.jsonl"), "a", encoding="utf-8") as fh:
            fh.write(json.dumps(line, ensure_ascii=False) + "\n")

    # ---- one call ----------------------------------------------------------------------------

    def call(self, name, body):
        """Run one action. Returns (http_status, response_dict)."""
        spec = self.actions.get(name)
        if spec is None:
            return 404, {"ok": False, "errors": [error("$", "unknown_action", "no action %r" % name,
                                                       known=sorted(self.actions))]}
        errors = self.validate(spec, body)
        rid = body.get("id") if isinstance(body, dict) else None
        dry = bool(body.get("dry_run")) if isinstance(body, dict) else False
        if errors:
            self.audit({"action": name, "id": rid, "dry_run": dry, "ok": False,
                        "codes": sorted(set(e["code"] for e in errors))})
            return 400, {"ok": False, "id": rid, "errors": errors}

        payload = {k: v for k, v in body.items() if k not in RESERVED}
        key = json.dumps(payload, sort_keys=True, ensure_ascii=False)
        with self._lock:
            if spec["mutating"] and not dry:
                stored = self._load_idem().get(name + ":" + rid)
                if stored is not None:
                    if stored["request"] != key:
                        self.audit({"action": name, "id": rid, "dry_run": False, "ok": False,
                                    "codes": ["id_reused_with_different_payload"]})
                        return 409, {"ok": False, "id": rid, "errors": [error(
                            "id", "id_reused_with_different_payload",
                            "this id was already used with a different body; use a new id for a new request")]}
                    self.audit({"action": name, "id": rid, "dry_run": False, "ok": True, "replayed": True})
                    return 200, dict(stored["response"], replayed=True)
            try:
                result = spec["handler"](payload, Context(self, name, rid, dry))
            except Rejected as exc:
                self.audit({"action": name, "id": rid, "dry_run": dry, "ok": False,
                            "codes": sorted(set(e.get("code", "rejected") for e in exc.errors))})
                return 400, {"ok": False, "id": rid, "errors": exc.errors}
            except Exception as exc:  # a handler bug must not take the server down
                self.audit({"action": name, "id": rid, "dry_run": dry, "ok": False, "codes": ["handler_error"]})
                return 500, {"ok": False, "id": rid, "errors": [error("$", "handler_error", "%s: %s" % (type(exc).__name__, exc))]}
            response = {"ok": True, "id": rid, "dry_run": dry, "replayed": False, "result": result}
            if spec["mutating"] and not dry:
                self._load_idem()[name + ":" + rid] = {"request": key, "response": response}
                self._save_idem()
            self.audit({"action": name, "id": rid, "dry_run": dry, "ok": True})
            return 200, response

    # ---- http --------------------------------------------------------------------------------

    def run(self, host="127.0.0.1", port=None):
        """Serve. `python server.py --sync-declaration` instead rewrites agentgo-app.json and exits."""
        app = self
        if "--sync-declaration" in sys.argv:
            merged = self.sync_declaration()
            print("agentgo-app.json updated: %d actions" % len(merged["actions"]))
            return
        if port is None:
            port = int(os.environ.get("PORT", "0") or 0) or self.default_port

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, fmt, *args):
                sys.stderr.write("%s - %s\n" % (self.address_string(), fmt % args))

            def _send(self, status, payload):
                raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                path = self.path.split("?", 1)[0]
                if path == "/api/ping":
                    # app and dir say whose answer this is: the runtime that started or finds a program
                    # at a port uses them to tell this app from another that holds the same port.
                    return self._send(200, {"ok": True, "app": app.name, "version": app.version, "dir": app.base_dir})
                if path == "/api/discover":
                    return self._send(200, app.describe())
                self._send(404, {"ok": False, "errors": [error("$", "not_found", "no such path")]})

            def do_POST(self):
                path = self.path.split("?", 1)[0]
                if not path.startswith("/api/"):
                    return self._send(404, {"ok": False, "errors": [error("$", "not_found", "no such path")]})
                try:
                    length = int(self.headers.get("Content-Length") or 0)
                except ValueError:
                    length = -1
                if length < 0 or length > MAX_BODY:
                    return self._send(413, {"ok": False, "errors": [error("$", "body_too_large", "at most %d bytes" % MAX_BODY)]})
                raw = self.rfile.read(length) if length else b"{}"
                try:
                    body = json.loads(raw.decode("utf-8") or "{}")
                except Exception as exc:
                    return self._send(400, {"ok": False, "errors": [error("$", "bad_json", "the body is not valid JSON: %s" % exc)]})
                status, payload = app.call(path[len("/api/"):], body)
                self._send(status, payload)

        server = ThreadingHTTPServer((host, port), Handler)
        server.daemon_threads = True
        for stream in (sys.stdout, sys.stderr):
            try:
                stream.reconfigure(encoding="utf-8")
            except Exception:
                pass
        print("%s listening on http://%s:%d" % (self.name, host, server.server_address[1]))
        sys.stdout.flush()
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
        finally:
            server.server_close()

"""Failures the scripted model can be told to produce, to see how Mate words them.

Say "触发错误 401" (or 402, 404, 429, 500, 503, 断流, 乱码) in a task and the model's answers to that turn fail the way
a real gateway's would. The engine then runs its two stages: the agent run fails, and so does the plain chat it falls
back on, so the turn ends with "错误: ...". Two switches change that:

  仅工具   only requests that carry tools fail: the plain-chat fallback succeeds, so the reply is the engine's
           "[能力降级] ..." notice followed by that answer
  仅一次   only the turn that carried the words fails; saying the same thing again (a retry) goes through

Requests that are not about the person's message (titles, background upkeep) never contain the words, so they pass.
"""
import re

TRIGGER = "触发错误"

# The bodies are what OpenAI-compatible gateways really send for these statuses.
HTTP = {
    "401": (401, {"error": {"message": "Incorrect API key provided: sk-fake***. You can find your API key at https://platform.openai.com/account/api-keys.",
                            "type": "invalid_request_error", "param": None, "code": "invalid_api_key"}}),
    "402": (402, {"error": {"message": "Insufficient Balance", "type": "unknown_error", "param": None, "code": "invalid_request_error"}}),
    "404": (404, {"error": {"message": "The model `fake-office` does not exist or you do not have access to it.",
                            "type": "invalid_request_error", "param": None, "code": "model_not_found"}}),
    "429": (429, {"error": {"message": "Rate limit reached for fake-office in organization org-x on requests per min (RPM): Limit 3, Used 3, Requested 1.",
                            "type": "requests", "param": None, "code": "rate_limit_exceeded"}}),
    "500": (500, {"error": {"message": "The server had an error while processing your request. Sorry about that!",
                            "type": "server_error", "param": None, "code": None}}),
    "503": (503, {"error": {"message": "The engine is currently overloaded, please try again later.",
                            "type": "server_error", "param": None, "code": None}}),
}
OTHER = ("断流", "乱码")

# (failure, words) -> how many messages from the person the conversation had when it first failed.
_first_turn = {}


def pick(text, turn, has_tools):
    """The failure this person message asks for ('401', '断流' ...), or None.

    `turn` is how many messages the person has sent in the conversation so far; `has_tools` whether the request offers tools."""
    m = re.search(TRIGGER + r"\s*[:：]?\s*(\d{3}|断流|乱码)", text or "")
    if not m:
        return None
    key = m.group(1)
    if key not in HTTP and key not in OTHER:
        return None
    if "仅工具" in text and not has_tools:
        return None
    if "仅一次" in text and _first_turn.setdefault((key, text), turn) != turn:
        return None
    return key


def respond(handler, key):
    """Answer the request the way the failure `key` would."""
    if key in HTTP:
        code, body = HTTP[key]
        return handler._json(code, body)
    handler.send_response(200)
    handler.send_header("Content-Type", "text/event-stream")
    handler.end_headers()
    if key == "断流":
        # One good chunk, then the connection ends without [DONE]: a proxy that dropped the stream.
        handler._sse({"id": "chatcmpl-fake", "object": "chat.completion.chunk", "model": "fake-office",
                      "choices": [{"index": 0, "delta": {"role": "assistant", "content": "好的，我先"}, "finish_reason": None}]})
        return
    # 乱码: a gateway's HTML error page where a chunk should be.
    handler.wfile.write(b"data: <html><body>502 Bad Gateway</body></html>\n\n")
    handler.wfile.flush()

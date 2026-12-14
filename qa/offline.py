"""Offline release checks. Run python3 qa/offline.py [path/to/dcl] with jsonschema."""
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile

from jsonschema import Draft202012Validator


ROOT = Path(__file__).resolve().parents[1]
MARKER = "private-qa-marker"
PHRASE = "It is worth noting that"
SENTENCE = f"{PHRASE} {MARKER} remains untested."
PREFIX = "別の文です。\r\n確認🔎。 "
DRAFT = (PREFIX + SENTENCE + "\n").encode()


def suite(binary, work):
    config = work / "config"
    config.mkdir(mode=0o700)
    env = {"PATH": "/usr/bin:/bin", "HOME": str(work), "XDG_CONFIG_HOME": str(config),
           "LC_ALL": "C.UTF-8", "NO_COLOR": "1"}
    runs = validated = 0
    validators = {}

    def run(*args, data=b"", code=0):
        nonlocal runs
        runs += 1
        proc = subprocess.run([binary, *args], input=data, capture_output=True,
                              cwd=work, env=env, timeout=15)
        assert proc.returncode == code, (args, proc.returncode, proc.stderr[:500])
        assert MARKER.encode() not in proc.stderr
        if "--text" not in args:
            assert MARKER.encode() not in proc.stdout and PHRASE.encode() not in proc.stdout
        if code == 2:
            assert proc.stdout == b"", args
            return proc.stderr
        assert proc.stderr == b"", (args, proc.stderr[:500])
        return proc.stdout

    def validate(kind, obj):
        nonlocal validated
        validators[kind].validate(obj)
        validated += 1
        return obj

    for kind in ("report", "error", "policy", "scan"):
        schema = json.loads(run("schema", kind))
        Draft202012Validator.check_schema(schema)
        validators[kind] = Draft202012Validator(schema)

    def reject(reason, *args, data=DRAFT):
        error = validate("error", json.loads(run(*args, data=data, code=2)))
        assert error["status"] == "error" and error["code"] == reason, (args, error)

    def report(obj, data, code, show=False):
        validate("report", obj)
        assert obj["complete"] and obj["status"] == ("revise" if code else "pass")
        assert obj["provider"] == "local" and obj["model"] == "builtin"
        assert obj["score_kind"] == "heuristic"
        assert obj["requests"] == obj["plan"]["body_bytes"] == 0
        assert not obj["plan"]["shares_raw_document"]
        assert obj["source_sha256"] == hashlib.sha256(data).hexdigest()
        if not show:
            serialized = json.dumps(obj)
            assert '"text":' not in serialized and MARKER not in serialized
        return obj

    def check(*args, data=DRAFT, code=1):
        raw = run("check", "--offline", *args, "-", data=data, code=code)
        return report(json.loads(raw), data, code, "--text" in args)

    # Offsets are zero-based UTF-8 bytes. Columns count code points from one.
    flagged = check()
    explicit = check("--text")
    for output in (flagged, explicit):
        unit, = output["units"]
        result, = unit["results"]
        assert result["rule"] == "filler" and result["flag"]
        assert result["percent"] == 95 and result["probability"] == 0.95
        assert result["match"]["id"] == unit["id"]
        for span, expected in ((unit, SENTENCE), (result["match"], PHRASE)):
            assert span["start_byte"] == len(PREFIX.encode())
            assert DRAFT[span["start_byte"]:span["end_byte"]].decode() == expected
            assert span["line"] == span["end_line"] == 2
            assert span["column"] == 1 + len(PREFIX.split("\n")[-1])
            assert span["end_column"] == span["column"] + len(expected)
            if output is explicit:
                assert span["text"] == expected
    full = check("--all")
    assert len(full["units"]) == full["unit_count"] == 3
    assert full["flagged_units"] == 1

    # No punctuation or paragraph boundaries are needed to locate a phrase.
    left = "待ち時間は十秒から八秒に減った"
    praise = "言うまでもなくこれは極めて重要な一歩だ"
    right = "翌日も八秒だった"
    clean = validate("scan", json.loads(run("scan", "--json", "-", data=(left + right).encode())))
    assert clean["status"] == "pass" and clean["findings"] == []
    for lead, name in (("", "-"), ("🔎\r\n# ", "note.txt"), ("🔎\r\n# ", "note.md")):
        prefix = lead + left
        raw = (prefix + praise + right).encode()
        if name != "-":
            (work / name).write_bytes(raw)
        for show in (False, True):
            result = run("scan", "--json", *(["--text"] if show else []), name,
                         data=raw if name == "-" else b"", code=1)
            obj = validate("scan", json.loads(result))
            assert obj["status"] == "revise" and obj["score_kind"] == "heuristic"
            hit, = obj["findings"]
            assert hit["rule"] == "praise"
            assert hit["start_char"] == len(prefix) + 1
            assert hit["last_char"] == len(prefix + praise)
            assert hit["line"] == prefix.count("\n") + 1
            assert hit["column"] == len(prefix.split("\n")[-1]) + 1
            assert raw[hit["start_byte"]:hit["end_byte"]].decode() == praise
            if show:
                assert hit["text"] == praise
            else:
                assert "text" not in hit and praise not in json.dumps(obj, ensure_ascii=False)

    before = (ROOT / "examples/before.txt").read_bytes()
    after = (ROOT / "examples/after.txt").read_bytes()
    original = check(data=before)
    revised = check(data=after, code=0)
    assert not revised["units"] and revised["flagged_units"] == 0
    assert {r["rule"] for u in original["units"] for r in u["results"]} == {
        "scope", "filler", "repeat"
    }

    policy = validate("policy", json.loads(run("policy")))
    assert policy["model_digest"] == flagged["model_digest"]
    path = work / "policy.json"
    path.write_text(json.dumps(policy), encoding="utf-8")
    pin = run("policy", "hash", path).decode().strip()
    assert pin == flagged["policy_sha256"]
    gate = ("gate", "--offline", "--policy", path, "--expect-policy")
    for draft, code in ((DRAFT, 1), (after, 0)):
        raw = run(*gate, pin, "-", data=draft, code=code)
        assert report(json.loads(raw), draft, code)["policy_sha256"] == pin
    reject("pin_required", "gate", "--offline", "-")
    reject("policy_mismatch", *gate, "0" * 64, "-")

    # Alternate pass/revise within one process. Recheck draft 1 after two others.
    drafts = [(DRAFT, 1, flagged), (after, 0, revised), (before, 1, original),
              (DRAFT, 1, flagged)]
    lines = [json.dumps({"id": f"d{i}", "text": data.decode()}, ensure_ascii=False)
             for i, (data, _, _) in enumerate(drafts)]
    session = ("session", "--offline", "--stdio")
    replies = run(*session, data="\n".join(lines).encode()).splitlines()
    assert len(replies) == len(lines)
    for i, (data, code, expected) in enumerate(drafts):
        reply = json.loads(replies[i])
        assert reply["id"] == f"d{i}" and reply["exit"] == code
        obj = report(reply["report"], data, code)
        assert obj["policy_sha256"] == pin and obj["units"] == expected["units"]
    reject("session_input", *session, data=b'{"id":}\n')
    reject("model_missing", *session, "--model", "unknown-model")
    reject("model_missing", "check", "--offline", "--profile", "unknown-model", "-")
    reject("provider_permission", "check", "--offline", "--provider", "google", "-")
    reject("invalid_request", "check", "--offline", "--nonexistent-option")
    reject("invalid_request", "eval", "--offline", "--repeat", "0")

    evaluation = json.loads(run("eval", "--offline", "--repeat", "2"))
    assert evaluation["status"] == "completed" and evaluation["repeats"] == 2
    assert evaluation["requests"] == evaluation["body_bytes"] == 0
    assert evaluation["pairs"] == 18 and evaluation["questions"] == 360
    result, = evaluation["results"]
    assert result["model_digest"] == flagged["model_digest"]
    overall = result["metrics"]["overall"]
    assert overall["flips"] == 0 and overall["flip_trials"] == 36
    assert overall["pairs"] == overall["correct_pairs"] == 36

    providers = ["local", "ollama", "google", "openai", "jev"]
    plan = json.loads(run("benchmark", "--dry-run", "--providers", ",".join(providers)))
    assert plan["status"] == "planned" and plan["cases_sha256"] == evaluation["cases_sha256"]
    assert [r["provider"] for r in plan["results"]] == providers
    assert plan["questions"] == 180 * len(providers) and plan["requests"] == 144
    for item in plan["results"]:
        assert "metrics" not in item and item["questions"] == 180
        assert item["requests"] == (0 if item["provider"] == "local" else 36)
        assert (item["body_bytes"] == 0) == (item["provider"] == "local")
    print(f"offline OK: {runs} CLI runs, {validated} schema validations, "
          f"{len(replies)} session drafts, 360 eval questions, {len(providers)} planned providers")


if __name__ == "__main__":
    if not __debug__ or len(sys.argv) > 2:
        raise SystemExit("Run python3 qa/offline.py [path/to/dcl] with assertions enabled")
    exe = Path(sys.argv[1]).resolve() if len(sys.argv) == 2 else ROOT / "bin/linux-amd64/dcl"
    with tempfile.TemporaryDirectory(prefix="dcl-offline-") as scratch:
        suite(exe, Path(scratch))

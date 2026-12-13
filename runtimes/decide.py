"""dcl's private UTF-8 JSONL bridge. Start via dcl, never from a preset."""
import argparse
import ctypes as C
import json
import math
import os
from pathlib import Path
import re
import sys

MAX_LINE = 1 << 20
ID = re.compile(r"[A-Za-z0-9_-]{1,64}")


class Failure(Exception):
    """Contains only a stable, non-sensitive code assigned by this bridge."""


def _unique(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("duplicate field")
    return obj


def decode(blob):
    return json.loads(blob.decode("utf-8"), object_pairs_hook=_unique)


def encode(obj):
    return json.dumps(obj, separators=(",", ":"), ensure_ascii=False, allow_nan=False).encode("utf-8")


def is_text(x):
    return bool(isinstance(x, str) and x.strip() and "\0" not in x and x.encode("utf-8"))


def request(blob):
    try:
        obj = decode(blob)
        if not isinstance(obj, dict) or set(obj) != {"model", "state", "questions"}:
            raise ValueError
        questions = obj["questions"]
        if not is_text(obj["model"]) or not is_text(obj["state"]):
            raise ValueError
        if not isinstance(questions, dict) or not 1 <= len(questions) <= 1024:
            raise ValueError
        for name, q in questions.items():
            if not ID.fullmatch(name) or not isinstance(q, dict) or set(q) != {"type", "instructions"}:
                raise ValueError
            if q["type"] != "noul" or not is_text(q["instructions"]):
                raise ValueError
        return obj
    except (ValueError, TypeError, RecursionError):
        raise Failure("invalid_request") from None


def validate(questions, result):
    answers = result.get("answers") if isinstance(result, dict) and "error" not in result else None
    if not isinstance(answers, dict) or answers.keys() != questions.keys():
        raise Failure("invalid_response")
    clean = {}
    for name, item in answers.items():
        if not isinstance(item, dict) or item.get("type") != "noul":
            raise Failure("invalid_response")
        p = item.get("noul")
        if type(p) not in (int, float) or not 0 <= p <= 1 or not math.isfinite(p):
            raise Failure("invalid_response")
        clean[name] = {"type": "noul", "noul": p}
    return clean


def inference_error(reason):
    limit = ("context limit", "exceeds question", "exceeds heading", "token budget",
             "context length", "maximum sequence length", "too many tokens")
    return Failure("context_limit" if any(t in str(reason).lower() for t in limit) else "inference")


class Laya:
    batch = 8

    def __init__(self, folder, library):
        try:
            self.lib = lib = C.CDLL(str(library))
            ptr, text = C.c_void_p, C.c_char_p

            def signature(fn, args, result):
                fn.argtypes = args
                fn.restype = result

            signature(lib.laya_api_version, [], C.c_int)
            if lib.laya_api_version() != 1:
                raise Failure("dependency")
            signature(lib.laya_create, [text, text], ptr)
            # The returned string belongs to the C library. Preserve its pointer.
            signature(lib.laya_predict, [ptr, text], ptr)
            signature(lib.laya_free_string, [ptr], None)
            signature(lib.laya_destroy, [ptr], None)
        except (OSError, AttributeError):
            raise Failure("dependency") from None
        opts = {"backend": "cpu", "allow_truncation": False,
                "threads": min(4, os.cpu_count() or 1)}
        self.handle = lib.laya_create(str(folder).encode("utf-8"), encode(opts))
        if not self.handle:
            raise Failure("model_load")

    def decide(self, state, questions):
        data = encode({"state": state, "questions": questions})
        ptr = self.lib.laya_predict(self.handle, data)
        if not ptr:
            raise Failure("inference")
        try:
            raw = C.string_at(ptr)
            if len(raw) > MAX_LINE:
                raise Failure("invalid_response")
            result = decode(raw)
        except (ValueError, RecursionError):
            raise Failure("invalid_response") from None
        finally:
            self.lib.laya_free_string(ptr)
        if not isinstance(result, dict):
            raise Failure("invalid_response")
        if "error" in result:
            raise inference_error(result["error"])
        rows = result.get("results")
        if not isinstance(rows, list) or len(rows) != 1:
            raise Failure("invalid_response")
        return rows[0]

    def close(self):
        if self.handle:
            self.lib.laya_destroy(self.handle)
            self.handle = None


class MLX:
    batch = 16

    def __init__(self, folder):
        # The package otherwise changes calibration silently when this file is absent.
        for name in ("calibration.json", "processor_config.json"):
            if not (folder / name).is_file():
                raise Failure("model_load")
        config = decode((folder / "config.json").read_bytes())
        if (config.get("model_type") != "lfm3_vl" or config.get("model_file")
                or config.get("architectures") != ["D1Model"]):
            raise Failure("model_load")
        index = folder / "model.safetensors.index.json"
        if index.exists():
            for shard in decode(index.read_bytes())["weight_map"].values():
                if not re.fullmatch(r"[A-Za-z0-9_.-]+\.safetensors", shard) or not (folder / shard).is_file():
                    raise Failure("model_load")
        try:
            from mlx_vlm import load
        except (ImportError, OSError):
            raise Failure("dependency") from None
        self.model, self.processor = load(str(folder), trust_remote_code=False, local_files_only=True)
        if not callable(getattr(self.model, "system_one", None)):
            raise Failure("dependency")

    def decide(self, state, questions):
        # Input is always plain text. Never forward caller-supplied media or paths.
        return self.model.system_one(state, questions)

    def close(self):
        self.processor = self.model = None


def load_runtime(args):
    try:
        path = Path(args.path)
        if not path.is_absolute() or not path.is_dir() or path.is_symlink():
            raise Failure("model_load")
        if args.runtime == "mlx" and not args.library:
            return MLX(path)
        if args.runtime == "liblayax" and args.library:
            lib = Path(args.library)
            if lib.is_absolute() and lib.is_file() and not lib.is_symlink():
                return Laya(path, lib)
        raise Failure("dependency")
    except Failure:
        raise
    except ImportError:
        raise Failure("dependency") from None
    except Exception:
        raise Failure("model_load") from None


def predict(runtime, obj):
    questions = obj["questions"]
    names, answers = list(questions), {}
    usage, known = {"input_tokens": 0, "output_tokens": 0}, True
    for pos in range(0, len(names), runtime.batch):
        subset = {k: questions[k] for k in names[pos:pos + runtime.batch]}
        result = runtime.decide(obj["state"], subset)
        answers.update(validate(subset, result))
        counts = result.get("usage")
        if not isinstance(counts, dict):
            known = False
        else:
            for key in usage:
                value = counts.get(key)
                if type(value) is not int or not 0 <= value < 2 ** 31:
                    raise Failure("invalid_response")
                usage[key] += value
    return {"answers": answers, "usage": usage} if known else {"answers": answers}


def serve(args, reader, writer):
    runtime = None
    try:
        while True:
            line = reader.readline(MAX_LINE + 1)
            if not line:
                return 0
            try:
                if len(line) > MAX_LINE or not line.endswith(b"\n"):
                    raise Failure("invalid_request")
                obj = request(line)
                if runtime is None:
                    runtime = load_runtime(args)
                    alias = obj["model"]
                if obj["model"] != alias:
                    raise Failure("invalid_request")
                result = predict(runtime, obj)
            except Failure as error:
                result = {"error": error.args[0]}
            except Exception as error:
                result = {"error": inference_error(error).args[0]}
            writer.write(encode(result) + b"\n")
            writer.flush()
            if "error" in result:
                return 2  # Parent discards the whole audit on failure.
    finally:
        if runtime is not None:
            runtime.close()


def offline(event, _args):
    if event in ("socket.connect", "socket.bind", "socket.getaddrinfo", "socket.sendto"):
        raise PermissionError("offline runtime")


def main():
    # Keep native log messages off the protocol stream, including import-time logs.
    with os.fdopen(os.dup(1), "wb") as writer, open(os.devnull, "wb") as null:
        os.dup2(null.fileno(), 1)
        os.dup2(null.fileno(), 2)
        os.environ.update(HF_HUB_OFFLINE="1", HF_HUB_DISABLE_TELEMETRY="1",
                          HF_HUB_DISABLE_IMPLICIT_TOKEN="1", TRANSFORMERS_OFFLINE="1",
                          TOKENIZERS_PARALLELISM="false")
        sys.addaudithook(offline)
        p = argparse.ArgumentParser(add_help=False, allow_abbrev=False)
        p.add_argument("--runtime", choices=("mlx", "liblayax"), required=True)
        p.add_argument("--path", required=True)
        p.add_argument("--library")
        return serve(p.parse_args(), sys.stdin.buffer, writer)


if __name__ == "__main__":
    sys.exit(main())

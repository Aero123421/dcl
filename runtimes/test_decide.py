"""Run python3 -I -B runtimes/test_decide.py. No imports from model folders."""
import ctypes
import io
import json
from pathlib import Path
import os
import subprocess
import sys
import tempfile
import types
import unittest
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import decide


def data(n=1):
    q = {"type": "noul", "instructions": "Does the sentence claim certainty?"}
    return {"model": "desk", "state": "一つの構成で試しました。",
            "questions": {f"q{i}": q for i in range(n)}}


def record(n=1):
    return decide.encode(data(n)) + b"\n"


def response(names):
    return {"answers": {name: {"type": "noul", "noul": 0.05, "confidence": 0.95} for name in names}}


def exercise(args, lines):
    out = io.BytesIO()
    rc = decide.serve(args, io.BytesIO(lines), out)
    return rc, [json.loads(b) for b in out.getvalue().splitlines()]


class Tests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.libfile = self.folder / "liblaya.so"
        self.libfile.touch()
        self.args = types.SimpleNamespace(path=str(self.folder), library=str(self.libfile),
                                          runtime="liblayax")

    def test_null_handle_or_bad_abi(self):
        lib = Mock()
        with patch.object(ctypes, "CDLL", return_value=lib):
            lib.laya_api_version.return_value = 2
            self.assertEqual(exercise(self.args, record()), (2, [{"error": "dependency"}]))
            lib.laya_create.assert_not_called()
            lib.laya_api_version.return_value = 1
            lib.laya_create.return_value = 0
            self.assertEqual(exercise(self.args, record()), (2, [{"error": "model_load"}]))

    def test_laya_release_and_noul(self):
        lib = Mock()
        lib.laya_api_version.return_value = 1
        lib.laya_create.return_value = 123
        lib.laya_predict.side_effect = [
            decide.encode({"results": [response(["q0"])]}),
            b'{"error":"private text exceeds heading token budget"}']
        with patch.object(ctypes, "CDLL", return_value=lib):
            self.assertEqual(exercise(self.args, record() * 2),
                             (2, [{"answers": {"q0": {"type": "noul", "noul": 0.05}}},
                                  {"error": "context_limit"}]))
        lib.laya_create.assert_called_once()
        self.assertFalse(json.loads(lib.laya_create.call_args.args[1])["allow_truncation"])
        self.assertEqual(lib.laya_predict.restype, ctypes.c_void_p)
        self.assertEqual(lib.laya_free_string.call_count, 2)
        lib.laya_destroy.assert_called_once_with(123)

    def test_mlx_stays_local_and_reuses_model(self):
        self.args.runtime, self.args.library = "mlx", None
        config = {"architectures": ["D1Model"], "model_type": "lfm3_vl"}
        (self.folder / "config.json").write_bytes(decide.encode(config))
        for name in ("processor_config.json", "calibration.json"):
            (self.folder / name).write_bytes(b"{}")
        model = Mock()
        model.system_one.side_effect = lambda state, q: dict(response(q), usage={"input_tokens": 20, "output_tokens": 0})
        load = Mock(return_value=(model, object()))
        with patch.dict(sys.modules, {"mlx_vlm": types.SimpleNamespace(load=load)}):
            rc, results = exercise(self.args, record(17) + record())
            self.assertEqual(rc, 0)
            self.assertEqual([len(r["answers"]) for r in results], [17, 1])
            self.assertEqual(model.system_one.call_count, 3)
            self.assertEqual([r["usage"]["input_tokens"] for r in results], [40, 20])
            load.assert_called_once_with(self.args.path, trust_remote_code=False, local_files_only=True)
            (self.folder / "model.safetensors.index.json").write_text(
                '{"weight_map":{"key":"../other.safetensors"}}', encoding="utf8")
            self.assertEqual(exercise(self.args, record()), (2, [{"error": "model_load"}]))
            load.assert_called_once()

    def test_protocol_errors(self):
        for line in [b'{"state":"private","state":"other"}\n', b'\xff\n', record()[:-1],
                     b'x' * (decide.MAX_LINE + 1), record().replace(b'noul', b'choice')]:
            self.assertEqual(exercise(self.args, line), (2, [{"error": "invalid_request"}]))
        runtime = Mock(batch=8)
        with patch.object(decide, "load_runtime", return_value=runtime):
            runtime.decide.side_effect = RuntimeError("private prompt text")
            self.assertEqual(exercise(self.args, record()), (2, [{"error": "inference"}]))
            runtime.close.assert_called_once()

    def test_answer_validation(self):
        for item in [False, None, -0.1, 1.01, float("nan"), float("inf"), "1"]:
            r = response(["q0"])
            r["answers"]["q0"]["noul"] = item
            with self.assertRaises(decide.Failure):
                decide.validate(data()["questions"], r)
        for r in [response(["wrong"]), response([]), response(["q0", "extra"])]:
            with self.assertRaises(decide.Failure):
                decide.validate(data()["questions"], r)

    def test_child_process_errors_hide_request(self):
        result = subprocess.run([sys.executable, "-I", "-B", "-u", decide.__file__,
                                 "--runtime", "mlx", "--path", self.args.path],
                                capture_output=True, timeout=8, input=record())
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, b'{"error":"model_load"}\n')
        self.assertEqual(result.stderr, b"")

    @unittest.skipUnless(os.environ.get("DCL_TEST_LAYA_DIR") and os.environ.get("DCL_TEST_LAYA_LIB"),
                         "optional integration requires a trusted model and library")
    def test_real_laya(self):
        long = data()
        long["state"] = "one " * 2000
        result = subprocess.run(
            [sys.executable, "-I", "-B", "-u", decide.__file__,
             "--runtime", "liblayax", "--path", os.environ["DCL_TEST_LAYA_DIR"],
             "--library", os.environ["DCL_TEST_LAYA_LIB"]], capture_output=True,
            timeout=120, input=record(2) + record() + decide.encode(long) + b"\n")
        self.assertEqual(result.stderr, b"")
        self.assertEqual(result.returncode, 2)
        first, second, error = map(json.loads, result.stdout.splitlines())
        self.assertGreater(first["usage"]["input_tokens"], 0)
        self.assertEqual(len(first["answers"]), 2)
        self.assertEqual(len(second["answers"]), 1)
        self.assertEqual(error, {"error": "context_limit"})


if __name__ == "__main__":
    unittest.main()

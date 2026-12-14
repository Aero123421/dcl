"""POSIX smoke test for the full-screen TUI. No network or keychain access."""
import json
import pathlib
import subprocess
import sys
import tempfile
import pexpect

binary = str(pathlib.Path(sys.argv[1]).resolve())
with tempfile.TemporaryDirectory() as root:
    work = pathlib.Path(root)
    env = dict(PATH="/usr/bin:/bin", TERM="xterm-256color", LANG="ja_JP.UTF-8",
               HOME=root, XDG_CONFIG_HOME=root, NO_COLOR="1")
    def spawn(*args, dimensions=(24,80)):
        return pexpect.spawn(binary, ["tui", *args], env=env, cwd=root,
                             dimensions=dimensions, encoding="utf-8", timeout=8)
    def finish(t):
        t.expect(pexpect.EOF)
        t.close()
        assert t.exitstatus == 0 and t.signalstatus is None
        return t.before

    t = spawn("--lang","en")
    t.expect("Provider")
    t.send("q")
    finish(t)
    def home():
        return pexpect.spawn(binary, ["--lang","en"], env=env, cwd=root, dimensions=(26,90), encoding="utf-8",timeout=8)
    t=home()
    t.expect("Review a file")
    t.send("l")
    t.expect("ファイルを検査")
    t.send("q")
    finish(t)
    (work/"原稿 - review").write_text("A short fact.")
    t=home()
    t.expect("Review a file")
    t.send("\r")
    t.expect("Type to filter")
    t.send("zzz\x1b[B\x15rvw\r")
    assert "0 findings" in finish(t)
    t=home()
    t.expect("Paste text")
    t.send("j\r")
    t.expect("Paste your text")
    t.send("It is worth noting that we waited.\x03")
    assert "Findings" not in finish(t)

    # Bracketed paste is masked, and cancellation never opens the vault.
    import io
    t = spawn("--lang","en","--keys")
    trace=io.StringIO()
    t.logfile_read=trace
    t.expect("Manage API keys")
    t.send("\r")
    t.expect("Paste your API key")
    marker="dummy-test-only-value"
    t.send("\x1b[200~"+marker+"\x1b[201~")
    t.expect("characters")
    t.send("\x03")
    t.expect("Manage API keys")
    t.send("\x1b")
    t.expect("Provider")
    t.send("q")
    finish(t)
    assert marker not in trace.getvalue()

    # Save a cloud policy locally, with no credentials or transmission.
    t = spawn()
    t.expect("判定先")
    t.send("\x1b[C")
    t.expect("未保存")
    t.send("s")
    t.expect("dcl-policy.json")
    t.expect("原稿の送信はありません")
    t.send("review.json\r")
    out = finish(t)
    assert "policy_sha256" in out
    assert json.loads((work/"review.json").read_text())["provider"]=="jev"
    assert not (work/"dcl-policy.json").exists()

    # Resize a small terminal, undo a change, save default settings.
    t = spawn(dimensions=(8,36))
    t.expect("画面を広げて")
    t.setwinsize(30,120)
    t.expect("判定先")
    t.send("l")
    t.expect("未保存")
    t.send("u")
    t.expect("取り消しました")
    t.send("s")
    t.expect("設定を保存")
    t.send("\r")
    finish(t)
    policy=work/"dcl-policy.json"
    assert json.loads(policy.read_text())["provider"]=="local"
    data = policy.read_bytes()

    # Colliding filenames must never overwrite or truncate a policy.
    t = spawn("--policy",str(policy))
    t.expect("判定先")
    t.send("s")
    t.expect("設定を保存")
    t.expect("dcl-policy-2.json")
    t.send("dcl-policy.json\r")
    t.expect("同名ファイル")
    t.send("\x15copy\r")
    finish(t)
    assert data==policy.read_bytes()==(work/"copy.json").read_bytes()

    # Offline report viewing and jumping to its rule.
    result=subprocess.run([binary,"demo"],cwd=root,env=env,capture_output=True)
    assert result.returncode==1
    report = work/"report.json"
    report.write_bytes(result.stdout)
    t=spawn("--report",str(report))
    t.expect("demo / revise")
    t.send("\r")
    t.expect("しきい値")
    t.send("q")
    finish(t)

    t=spawn()
    t.expect("判定先")
    t.send("l")
    t.expect("未保存")
    t.send("q")
    t.expect("破棄して終了")
    t.send("jj\r")
    finish(t)
    assert sorted(i.name for i in work.glob("*.json"))==["copy.json","dcl-policy.json","report.json","review.json"]
    # Only a synthetic environment variable is inspected. No keychain call.
    env["DCL_JEV_API_KEY"] = "offline-status-test-only"
    t = spawn()
    t.expect("判定先")
    t.send("ljj\r")
    t.expect("状態を確認")
    t.send("\r")
    t.expect("環境変数")
    assert env["DCL_JEV_API_KEY"] not in t.before
    t.send("q")
    t.expect("破棄して終了")
    t.send("jj\r")
    finish(t)
    # An empty answer cancels before any key lookup or request.
    for filename in ["a.txt","b.txt"]:
        (work/filename).write_text("private-example-body")
    t=pexpect.spawn(binary,["a.txt","b.txt","--provider","openai","--allow-cloud"],env=env,cwd=root,encoding="utf-8",timeout=8)
    t.expect("OpenAI")
    t.expect("a.txt")
    t.expect("b.txt")
    t.expect("Enter で中止")
    t.send("\r")
    t.expect("送信を中止")
    t.expect(pexpect.EOF)
    t.close()
    assert t.exitstatus==2
print("Success: 12 terminal sessions including resize, local policy save, undo, save conflict, report jump, discard and credential status.")

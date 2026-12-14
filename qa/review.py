"""Exercise the everyday CLI, shell completion, Git selectors and watch mode."""
import json
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import select

binary = Path(sys.argv[1]).resolve()
with tempfile.TemporaryDirectory() as temp:
    root = Path(temp)
    env = dict(HOME=temp, XDG_CONFIG_HOME=temp, PATH=f"{binary.parent}:/usr/bin:/bin",
               DCL_LANG="en", LC_ALL="C.UTF-8", NO_COLOR="1")
    opts = dict(env=env, cwd=root, text=True)
    def run(*args, code=0, stdin=None):
        p = subprocess.run([binary,*args], input=stdin, capture_output=True, timeout=8, **opts)
        assert p.returncode == code, (args, p.returncode, p.stderr, p.stdout[:500])
        return p.stdout if code != 2 else p.stderr

    doc = root/"原稿 1.txt"
    clean = "Wait time fell by two seconds.\n"
    bad = "It is worth noting that the wait fell.\n"
    doc.write_text(clean + bad + "<script>alert(1)</script>")
    assert "原稿 1.txt:2:1" in run(doc, code=1)
    assert "stdin characters" in run("-", stdin=bad, code=1)
    assert run("--quiet",doc,code=1)==""
    assert "It is worth" not in run(doc,"--json",code=1)
    html = run(doc,"--html",code=1)
    assert "<mark " in html and "&lt;script&gt;" in html and "<script>" not in html
    assert "scan" in run("scna",code=2)
    run("init")
    run("init",code=2)
    (root/".dcl.json").write_text('{"allow-cloud":true}')
    assert "unsupported project" in run(doc,code=2)
    (root/".dcl.json").write_text('{"format":"plain"}')
    assert json.loads(run("--prompt","矛盾","--suggest"))["settings"]["context"] >= 256
    (root/"draft").write_text(clean)
    (root/".gitignore").write_text("ignored/\n")
    (root/".dclignore").write_text("skip*.txt\n!skipOK.txt\n")
    (root/"ignored").mkdir()
    for name in ("ignored/a.txt","skip.md.txt","skipOK.txt"):
        (root/name).write_text(clean)
    assert json.loads(run(".", "--json","--summary",code=1))["files"]==3
    assert json.loads(run(doc, "draft","--json",code=1))[1]["status"]=="pass"
    assert json.loads(run("diff",doc,"draft","--json"))["filler"]==dict(before=1,after=0,new=0)
    assert "Nothing sent" in run(".","--dry-run","--provider","openai")
    approval=json.loads(run(".","--dry-run","--provider","openai","--json"))[0]["selection_sha256"]
    (root/"draft").write_text("Edited")
    assert "confirm-files" in run(".","--provider","openai","--allow-cloud","--confirm-files",approval,code=2)
    (root/"draft").write_text(clean)
    assert "explicit file" in run(".","--allow-cloud","--provider","openai",code=2)
    profile = root/".bashrc"
    profile.write_text("# prior settings")
    run("completion","install","bash")
    run("completion","install","bash")
    assert profile.read_text().count(">>> dcl completion >>>")==1
    cmd = 'source ~/.bashrc; COMP_WORDS=(dcl 原); COMP_CWORD=1; _dcl_complete; printf "%s\\n" "${COMPREPLY[@]}"'
    assert doc.name in subprocess.check_output(["bash","-c",cmd], **opts)
    run("completion","uninstall","bash")
    assert profile.read_text()=="# prior settings"
    assert "ollama" in run("__complete","--provider")
    assert "builtin" in run("__complete","--model")
    assert "security-report" in run("__complete","--preset")
    def git(*args):
        subprocess.run(["git",*args],capture_output=True,check=True,**opts)
    git("init")
    doc.write_text(bad+clean)
    git("add",".")
    git("-c","user.name=QA","-c","user.email=qa@example.org","commit","-m","baseline")
    doc.write_text(bad+clean+bad)
    git("add",doc.name)
    doc.write_text(bad+clean+"Another fact.\n")
    staged=json.loads(run("--staged","--json",code=1))
    assert len(staged["findings"])==1 and staged["findings"][0]["line"]==3, staged
    assert json.loads(run("--since","HEAD","--json"))["findings"]==[]
    (root/"new.md").write_text(bad)
    assert json.loads(run("--changed","--summary","--json",code=1))["findings"]==1
    with subprocess.Popen([binary,"draft","--watch","--json"],stdout=subprocess.PIPE,**opts) as proc:
        try:
            def next_status():
                assert select.select([proc.stdout],[],[],5)[0]
                return json.loads(proc.stdout.readline())["status"]
            assert next_status()=="pass"
            (root/"draft").write_text(bad)
            assert next_status()=="revise"
        finally:
            proc.send_signal(signal.SIGINT)
            assert proc.wait(timeout=5)==0
print("Review, ignore rules, shell completion, Git selectors and watch passed.")

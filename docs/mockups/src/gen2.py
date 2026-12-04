import os, subprocess
D = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(D, "final")
os.makedirs(OUT, exist_ok=True)

def page(name, inner, w=1280, h=820):
    html = f'<html><head><link rel="stylesheet" href="../ui.css"></head><body>{inner}</body></html>'
    p = os.path.join(OUT, name + ".html")
    open(p, "w", encoding="utf-8").write(html.replace('src="icon.svg"', 'src="../icon.svg"'))
    out = os.path.join(OUT, name + ".png")
    chrome = r"C:/Program Files/Google/Chrome/Application/chrome.exe"
    subprocess.run([chrome, "--headless=new", "--disable-gpu", "--hide-scrollbars",
                    "--user-data-dir=" + os.path.join(D, "prof"), f"--window-size={w},{h}",
                    "--screenshot=" + out, "file:///" + p.replace("\\", "/")], capture_output=True, timeout=60)
    print(name, os.path.getsize(out))

PROJECTS = [("SA", "San Acceptance", 2), ("ST", "San Tower", 2), ("SR", "San Remote", 0), ("JM", "Justmart", 1)]

def sidebar(active):
    items = ""
    for k, n, f in PROJECTS:
        on = " on" if n == active else ""
        dot = f'<span class="dotr">{f}</span>' if f else ""
        items += f'<a class="{on}"><span class="k mono">{k}</span><span class="n">{n}</span>{dot}</a>'
    allon = " on" if active is None else ""
    return f'''<div class="side">
<div class="brand"><img src="icon.svg">San Acceptance</div>
<div class="nav"><a class="{allon}"><span class="k">▦</span><span class="n">All projects</span></a></div>
<div class="nav-label">Projects</div>
<div class="nav">{items}<a><span class="k">＋</span><span class="n" style="color:#71717a">Add project</span></a></div>
<div class="foot">
<div class="conn"><span class="g"></span> Connected · <span class="mono">127.0.0.1:7485</span></div>
<div style="display:flex;justify-content:space-between;align-items:center">Language <span class="lang"><span class="on">EN</span><span>ID</span></span></div>
<div style="display:flex;justify-content:space-between;align-items:center">Theme <span class="lang"><span class="on">☀ Light</span><span>☾ Dark</span></span></div>
</div></div>'''

TAGC = {"smoke": ("#fef3c7", "#92400e"), "runs": ("#dbeafe", "#1e40af"), "scenarios": ("#ede9fe", "#5b21b6"),
        "projects": ("#e0f2fe", "#075985"), "side panel": ("#fce7f3", "#9d174d"), "tags": ("#dcfce7", "#166534"),
        "mcp": ("#f3e8ff", "#6b21a8"), "ui": ("#ffedd5", "#9a3412"), "extension": ("#ccfbf1", "#115e59"),
        "editor": ("#dbeafe", "#1e40af"), "schedule": ("#fef3c7", "#92400e"), "connections": ("#fce7f3", "#9d174d")}
def tag(t): bg, fg = TAGC[t]; return f'<span class="tag" style="background:{bg};color:{fg}">{t}</span>'
def pills(c):  # c = "U+I+E-M+" style: dict
    out = ""
    for L in "UIEM":
        st = c.get(L, "na")
        out += f'<span class="pill {st}">{L}{" ✓" if st=="ok" else " ✗" if st=="ko" else ""}</span>'
    return out
sym = {"pass": '<span class="pass">✓</span>', "fail": '<span class="fail">✗</span>', "none": '<span class="none">–</span>'}

SC = [
    ("SA-001", "Add a project", "approved", ["projects", "smoke"], {"U": "ok", "I": "ok", "M": "ok"}, ""),
    ("SA-002", "Add a scenario with situation, action and result", "approved", ["scenarios", "smoke"], {"U": "ok", "I": "ok", "M": "ok"}, ""),
    ("SA-003", "Change a status; it is logged as a decision", "built", ["scenarios"], {"U": "ok"}, ""),
    ("SA-004", "Run the automated tests from the page", "built", ["runs", "smoke"], {"U": "ok", "I": "ko", "M": "ok"}, "failing"),
    ("SA-005", "See a run live while it runs", "built", ["runs"], {"I": "ok", "E": "ok"}, ""),
    ("SA-006", "Mark a scenario passed in the side panel", "built", ["side panel"], {"M": "ok"}, "no test"),
    ("SA-007", "Attach a screenshot of the tab", "built", ["side panel"], {"M": "ok"}, "no test"),
    ("SA-008", "Side panel finds the project from the tab", "agreed", ["side panel"], {}, ""),
    ("SA-009", "Toolbar badge shows the failing count", "agreed", ["extension"], {}, ""),
    ("SA-010", "Run tests by tag", "approved", ["runs", "tags"], {"U": "ok", "I": "ko"}, "approved but failing"),
    ("SA-011", "Agents read and update scenarios through MCP", "proposed", ["mcp"], {}, ""),
    ("SA-012", "Switch the UI between English and Indonesian", "proposed", ["ui"], {}, ""),
]
TITLE = {i: t for i, t, *_ in SC}

def bar(parts):
    colors = {"approved": "#22c55e", "built": "#8b5cf6", "agreed": "#3b82f6", "proposed": "#d4d4d8"}
    tot = sum(v for _, v in parts)
    return '<div class="bar">' + "".join(f'<i style="width:{v*100/tot}%;background:{colors[k]}"></i>' for k, v in parts) + "</div>"

# 1. All projects --------------------------------------------------------------
data = [
    ("San Acceptance", "SA", "~/code/san_acceptance", [("approved", 3), ("built", 5), ("agreed", 2), ("proposed", 2)],
     "Unit 8/8 · Integration 4/6", "12 min ago", "a1b2c3d", ["2 failing", "2 no test"], "unit 6 · integration 6 · e2e 1 · manual 6", True),
    ("San Tower", "ST", "~/code/san_tower", [("approved", 14), ("built", 6), ("agreed", 3), ("proposed", 1)],
     "E2E 7/9", "1 h ago", "cb9c7a6", ["2 failing"], "unit 18 · integration 9 · e2e 9 · manual 12", False),
    ("San Remote", "SR", "~/code/san_remote", [("approved", 9), ("built", 2), ("proposed", 2)],
     "All 11/11", "yesterday", "7f3e210", [], "unit 11 · integration 4 · e2e 0 · manual 3", False),
    ("Justmart", "JM", "~/code/justmart", [("approved", 21), ("built", 4), ("agreed", 2)],
     "All 24/25", "3 days ago", "e44a9b1", ["1 failing", "1 approved but failing"], "unit 20 · integration 12 · e2e 6 · manual 15", False),
]
cards = ""
for n, k, path, parts, res, when, sha, warns, cov, watch in data:
    tot = sum(v for _, v in parts)
    legend = " · ".join(f"{v} {s}" for s, v in parts)
    wb = "".join(f'<span class="b {"rejected" if "failing" in w else "warn"}" style="margin-right:6px">{w}</span>' for w in warns) or '<span class="b approved">all good</span>'
    wt = '<span class="b approved" style="margin-left:auto">● Watching · unit</span>' if watch else ""
    ok = all(a == b for a, b in [x.split()[-1].split("/") for x in res.split(" · ")])
    cards += f'''<div class="card">
<div style="display:flex;align-items:center;gap:8px"><span class="b proposed mono">{k}</span><b style="font-size:16px">{n}</b>{wt}</div>
<div class="muted mono" style="margin:4px 0 12px">{path}</div>
<div style="display:flex;justify-content:space-between;font-size:13px;margin-bottom:6px"><b>{tot} scenarios</b><span class="muted">{legend}</span></div>
{bar(parts)}
<div style="margin-top:12px;font-size:13px">Last run: {" · ".join(f'<b class="{"pass" if x.split()[-1].split("/")[0]==x.split()[-1].split("/")[1] else "fail"}">{x}</b>' for x in res.split(" · "))} <span class="muted">· {when} · <span class="mono">{sha}</span></span></div>
<div class="muted" style="margin-top:4px">Tests: {cov}</div>
<div style="margin-top:10px">{wb}</div></div>'''
inner = sidebar(None) + f'''<div class="main"><div class="top" style="padding-bottom:16px">
<div class="h1">All projects<span class="sp"></span><span class="btn">▶ Run all</span><span class="btn p">＋ Add project</span></div>
<div class="muted" style="margin-top:6px">A project is a folder with a <span class="mono">san_acceptance.yaml</span>; its scenarios are files in <span class="mono">acceptance/</span></div></div>
<div class="body"><div class="grid3" style="grid-template-columns:repeat(2,1fr)">{cards}</div></div></div>'''
page("1_projects", '<div class="app">' + inner + "</div>", 1280, 760)

# 2. Scenarios (Run menu open) ---------------------------------------------------
def scen_table(rows_hl=True):
    rows = ""
    for i, t, s, tags, cov, w in SC:
        wcls = "rejected" if "failing" in w else "warn"
        wb = f'<span class="b {wcls}">⚠ {w}</span>' if w else ""
        hl = ' class="hl"' if ("ko" in cov.values() and rows_hl) else ""
        rows += (f'<tr{hl}><td class="mono"><b>{i}</b></td><td>{t}<div style="margin-top:3px">{"".join(tag(x) for x in tags)}</div></td>'
                 f'<td><span class="b {s}">{s}</span></td><td style="white-space:nowrap">{pills(cov)}</td><td>{wb}</td></tr>')
    return ('<table><tr><th style="width:76px">ID</th><th>Scenario</th><th style="width:96px">Status</th>'
            '<th style="width:150px">Unit · Integ · E2E · Manual</th><th style="width:190px">Warnings</th></tr>' + rows + "</table>")
stats = "".join(f'<div class="stat"><div class="v {c}">{v}</div><div class="l">{l}</div></div>' for v, l, c in
                [(12, "scenarios", ""), (3, "approved", ""), (5, "built", ""), (2, "agreed", ""), (2, "proposed", ""), (2, "failing", "fail"), (2, "no test", "")])
tagstrip = " ".join(f'{tag(t)}<span class="muted" style="margin-right:10px">{n}{" · " + f if f else ""}</span>' for t, n, f in
                    [("smoke", 3, "1 failing"), ("runs", 3, "2 failing"), ("scenarios", 2, ""), ("side panel", 3, ""), ("projects", 1, ""), ("tags", 1, "1 failing"), ("mcp", 1, ""), ("ui", 1, ""), ("extension", 1, "")])
runmenu = '''<div class="menu"><div class="lbl">Run by type</div><div class="on"><b>All types</b> <span class="muted">· 3 commands</span></div><div>Unit <span class="muted">· go test</span></div>
<div>Integration <span class="muted">· go test -tags integration</span></div><div>E2E <span class="muted">· playwright</span></div><hr>
<div class="lbl">Run by tag</div><div>''' + tag("smoke") + ''' <span class="muted">3 scenarios</span></div><div>''' + tag("runs") + ''' <span class="muted">3 scenarios</span></div><div>''' + tag("scenarios") + ''' <span class="muted">2 scenarios</span></div><hr><div>Only failing (2)</div></div>'''
inner = sidebar("San Acceptance") + f'''<div class="main"><div class="top">
<div class="crumb">Projects / San Acceptance</div>
<div class="h1"><span class="b proposed mono" style="font-size:13px">SA</span>San Acceptance<span class="sp"></span>
<span class="sw swon" style="margin-right:8px"><i></i> Watch <span class="muted">(unit)</span></span>
<span style="position:relative"><span class="btn">▶ Run tests ▾</span>{runmenu}</span><span class="btn p">＋ New scenario</span></div>
<div class="tabs"><span class="on">Scenarios</span><span>Runs</span><span>Settings</span></div></div>
<div class="body"><div class="stats">{stats}</div>
<div style="margin-bottom:14px;font-size:13px"><span class="muted" style="margin-right:8px">Tags</span>{tagstrip}</div>
<div class="filters"><span class="input" style="width:230px">🔍 Search scenarios…</span><span class="sel">Status: All ▾</span><span class="sel">Result: All ▾</span><span class="sel">Type: All ▾</span><span class="sel">Tag: All ▾</span><span class="sw"><i></i> Warnings only</span>
<span style="flex:1"></span><span class="b warn">⚠ 1 test without a scenario</span></div>
{scen_table()}
<div class="muted" style="margin-top:8px"><span class="pill ok">U ✓</span> passed · <span class="pill ko">I ✗</span> failed · <span class="pill na">E</span> no test of that type</div>
</div></div>'''
page("2_scenarios", '<div class="app">' + inner + "</div>", 1280, 1080)

# 3. Scenario detail ---------------------------------------------------------------
tests = [("Unit", "pass", "TestRunner/SA-004_starts_run", "internal/run", "12 min ago"),
         ("Unit", "pass", "TestRunner/SA-004_records_commit", "internal/run", "12 min ago"),
         ("Integration", "fail", "TestAcceptance/SA-004_run_tests_from_page", "acceptance_test.go", "12 min ago"),
         ("Manual", "pass", "Session #7 · “Run starts, progress shows” · 2 screenshots", "", "today 10:48")]
trows = "".join(f'<tr{" class=hl" if r=="fail" else ""}><td>{sym[r]}</td><td><span class="type">{k}</span></td><td class="mono" style="font-size:12px">{n}</td><td class="muted">{w}</td></tr>' for k, r, n, f, w in tests)
cov = "".join(f'<div class="card" style="padding:10px 12px;text-align:center"><div class="muted">{k}</div><div style="font-size:18px;margin-top:2px" class="{c}">{v}</div></div>'
              for k, v, c in [("Unit", "✓ 2/2", "pass"), ("Integration", "✗ 0/1", "fail"), ("E2E", "– none", "none"), ("Manual", "✓ pass", "pass")])
hist = [("fail", "Integration", "Run #42", "12 min ago", "a1b2c3d"), ("pass", "Unit", "Run #42", "12 min ago", "a1b2c3d"),
        ("pass", "Manual", "Session #7", "today 10:48", "a1b2c3d"), ("pass", "Integration", "Run #41", "yesterday", "9c0d11e")]
hrows = "".join(f'<tr><td>{sym[r]}</td><td><span class="type">{k}</span></td><td style="white-space:nowrap">{run}</td><td class="muted" style="white-space:nowrap">{w}</td><td class="mono">{sha}</td></tr>' for r, k, run, w, sha in hist)
inner = sidebar("San Acceptance") + f'''<div class="main"><div class="top" style="padding-bottom:14px">
<div class="crumb">Projects / San Acceptance / Scenarios</div>
<div class="h1"><span class="mono" style="font-size:20px">SA-004</span> Run the automated tests from the page<span class="sp"></span>
<span class="b built" style="font-size:13px;padding:5px 10px">built ▾</span><span class="btn">▶ Run this</span><span class="btn">✎ Edit</span></div>
<div style="margin-top:8px;display:flex;align-items:center;gap:6px">{tag("runs")}{tag("smoke")}<span class="b rejected">⚠ failing since run #42</span>
<span class="muted" style="margin-left:auto">File <span class="mono">acceptance/SA-004.md</span> · committed</span></div></div>
<div class="body" style="display:grid;grid-template-columns:1fr 380px;gap:22px">
<div>
<div class="grid3" style="margin-bottom:16px">
<div class="card"><div class="sec">Situation</div>A project has test commands and its folder exists</div>
<div class="card"><div class="sec">Action</div>The user presses <b>Run tests</b> on the project page</div>
<div class="card"><div class="sec">Expected result</div>Each scenario shows pass or fail with the commit, and failures keep their output</div></div>
<div class="sec">Coverage</div>
<div style="display:grid;grid-template-columns:repeat(4,1fr);gap:10px;margin-bottom:16px">{cov}</div>
<div class="sec">Tests</div>
<table style="margin-bottom:14px"><tr><th style="width:30px"></th><th style="width:100px">Type</th><th>Test</th><th style="width:100px">Last run</th></tr>{trows}</table>
<div class="sec">Failure · Integration · run #42</div>
<pre>=== RUN   TestAcceptance/SA-004_run_tests_from_page
    acceptance_test.go:212: want 12 results, got 11
--- FAIL: TestAcceptance/SA-004_run_tests_from_page (1.84s)</pre>
</div>
<div>
<div class="sec">Screenshots · session #7</div>
<div style="display:flex;gap:10px;margin-bottom:18px"><div class="shot"></div><div class="shot"></div></div>
<div class="sec">History</div>
<table style="margin-bottom:18px;font-size:12.5px"><tr><th></th><th>Type</th><th>Run</th><th>When</th><th>Commit</th></tr>{hrows}</table>
<div style="display:flex;align-items:center;margin-bottom:8px"><div class="sec" style="margin:0;flex:1">Decision log</div><span class="btn sm">＋ Add</span></div>
<div class="card" style="padding:10px 12px;margin-bottom:8px"><div class="muted">2026-12-04 · agreed → built</div>Built with live progress over a server stream.</div>
<div class="card" style="padding:10px 12px"><div class="muted">2026-12-03 · proposed → agreed</div>The server runs the project's test commands.</div>
</div></div></div>'''
page("3_scenario", '<div class="app">' + inner + "</div>", 1280, 900)

# 4. Live run ------------------------------------------------------------------------
live = [("SA-001", "Unit", "pass", "0.4s"), ("SA-002", "Unit", "pass", "0.6s"), ("SA-003", "Unit", "pass", "0.3s"), ("SA-004", "Integration", "fail", "1.8s"),
        ("SA-005", "Integration", "pass", "2.1s"), ("SA-010", "Integration", "run", ""), ("SA-001", "Integration", "wait", ""), ("SA-002", "Integration", "wait", ""), ("SA-010", "Unit", "wait", "")]
ls = {"pass": '<span class="pass">✓ pass</span>', "fail": '<span class="fail">✗ fail</span>',
      "run": '<span style="color:#2563eb;font-weight:700;white-space:nowrap">● running</span>', "wait": '<span class="none">pending</span>'}
lrows = "".join(f'<tr{" class=hl" if s=="fail" else ""}><td class="mono"><b>{i}</b></td><td>{TITLE[i]}</td><td><span class="type">{k}</span></td><td>{ls[s]}</td><td class="muted">{t}</td></tr>' for i, k, s, t in live)
other = [("pass", "TestStore_Migrate", "Unit"), ("pass", "TestParseJUnit", "Unit"), ("fail", "TestWatch_Debounce", "Unit")]
orows = "".join(f'<tr{" class=hl" if r=="fail" else ""}><td>{sym[r]}</td><td class="mono" style="font-size:12px">{n}</td><td><span class="type">{k}</span></td></tr>' for r, n, k in other)
counters = "".join(f'<div class="stat" style="min-width:130px"><div class="v" style="color:{c}">{v}</div><div class="l">{l}</div></div>' for v, l, c in
                   [(1, "● running", "#2563eb"), (4, "✓ passed", "#16a34a"), (1, "✗ failed", "#dc2626"), (3, "pending", "#71717a"), ("5/9", "done", "#18181b")])
inner = sidebar("San Acceptance") + f'''<div class="main"><div class="top">
<div class="crumb">Projects / San Acceptance / Runs</div>
<div class="h1">Run #43 <span class="b agreed" style="font-size:13px">● running 0:34</span><span class="sp"></span><span class="btn red">■ Stop</span></div>
<div class="muted" style="margin-top:6px">Unit + Integration · all tags · commit <span class="mono">a1b2c3d</span> + uncommitted changes · started by Watch</div>
<div class="tabs"><span>Scenarios</span><span class="on">Runs</span><span>Settings</span></div></div>
<div class="body">
<div class="stats">{counters}</div>
<div class="bar" style="height:10px;margin-bottom:18px"><i style="width:44.4%;background:#22c55e"></i><i style="width:11.1%;background:#ef4444"></i><i style="width:6%;background:#93c5fd"></i></div>
<div style="display:grid;grid-template-columns:1.6fr 1fr;gap:22px">
<div><div class="sec">Scenarios</div>
<table><tr><th style="width:70px">ID</th><th>Scenario</th><th style="width:96px">Type</th><th style="width:90px">Result</th><th style="width:44px">Time</th></tr>{lrows}</table>
<div class="sec" style="margin-top:16px">Other tests · 1 failed</div>
<table><tr><th style="width:30px"></th><th>Test</th><th style="width:96px">Type</th></tr>{orows}</table></div>
<div><div class="sec">Output · live</div>
<pre style="height:560px;font-size:11px">[unit] === RUN   TestRunner/SA-001_add_project
[unit] --- PASS: TestRunner/SA-001_add_project (0.41s)
[unit] --- PASS: TestRunner/SA-002_add_scenario (0.62s)
[unit] --- PASS: TestRunner/SA-003_change_status (0.30s)
[unit] --- FAIL: TestWatch_Debounce (0.05s)
[unit]     watch_test.go:40: want 1 run, got 2
[integration] === RUN   TestAcceptance/SA-004_run_tests_from_page
[integration]     acceptance_test.go:212: want 12 results, got 11
[integration] --- FAIL: TestAcceptance/SA-004_run_tests_from_page (1.84s)
[integration] --- PASS: TestAcceptance/SA-005_live_run (2.10s)
[integration] === RUN   TestAcceptance/SA-010_run_by_tag
<span style="color:#60a5fa">▍</span></pre></div></div></div></div>'''
page("4_run_live", '<div class="app">' + inner + "</div>", 1280, 1090)

# 5. Edit drawer over the list -----------------------------------------------------------
drawer = f'''<div style="position:absolute;inset:0;background:rgba(24,24,27,.45)"></div>
<div style="position:absolute;right:0;top:0;bottom:0;width:470px;background:#fff;box-shadow:-10px 0 30px rgba(0,0,0,.2);display:flex;flex-direction:column">
<div style="padding:16px 20px;border-bottom:1px solid #e4e4e7;display:flex;align-items:center"><b style="font-size:16px;flex:1">Edit <span class="mono">SA-004</span></b><span class="muted" style="font-size:18px">✕</span></div>
<div style="padding:18px 20px;flex:1;overflow:hidden">
<div class="field"><label>Title</label><div class="in">Run the automated tests from the page</div></div>
<div style="display:grid;grid-template-columns:1fr 1fr;gap:12px">
<div class="field"><label>Status</label><div class="in">approved ▾ <span class="muted">(was built)</span></div></div>
<div class="field"><label>Tags</label><div class="in">{tag("runs")}{tag("smoke")}<span class="muted">add…</span></div></div></div>
<div class="field"><label>Situation</label><div class="in" style="height:48px">A project has test commands and its folder exists</div></div>
<div class="field"><label>Action</label><div class="in" style="height:48px">The user presses Run tests on the project page</div></div>
<div class="field"><label>Expected result</label><div class="in" style="height:64px">Each scenario shows pass or fail with the commit, and failures keep their output</div></div>
<div style="background:#f0fdf4;border:1px solid #bbf7d0;border-radius:8px;padding:12px">
<div style="font-size:13px;font-weight:600;margin-bottom:6px">Status built → approved · goes into the decision log</div>
<div class="in" style="height:44px;color:#a1a1aa">Note or quote (optional)…</div></div>
</div>
<div style="padding:14px 20px;border-top:1px solid #e4e4e7;display:flex;align-items:center;gap:8px">
<span class="muted" style="flex:1">Saves to <span class="mono">acceptance/SA-004.md</span></span><span class="btn">Cancel</span><span class="btn p">Save</span></div></div>'''
inner = sidebar("San Acceptance") + f'''<div class="main"><div class="top">
<div class="crumb">Projects / San Acceptance</div>
<div class="h1"><span class="b proposed mono" style="font-size:13px">SA</span>San Acceptance<span class="sp"></span><span class="btn">▶ Run tests ▾</span><span class="btn p">＋ New scenario</span></div>
<div class="tabs"><span class="on">Scenarios</span><span>Runs</span><span>Settings</span></div></div>
<div class="body">{scen_table(False)}</div></div>'''
page("5_edit_drawer", '<div class="app" style="position:relative">' + inner + drawer + "</div>", 1280, 820)

# 6. Side panel ---------------------------------------------------------------------------
def sprow(i, t, cov):
    return f'<div style="display:flex;gap:8px;align-items:center;padding:8px 12px;border-bottom:1px solid #f4f4f5"><span class="mono" style="width:52px"><b>{i}</b></span><span style="flex:1;font-size:13px">{t}</span><span style="white-space:nowrap;transform:scale(.85);transform-origin:right">{pills(cov)}</span></div>'
rows1 = sprow("ST-001", "Create a workflow in the editor", {"U": "ok", "E": "ok", "M": "ok"}) + sprow("ST-002", "Run a workflow by hand", {"U": "ok", "E": "ok"}) + sprow("ST-005", "Schedule a workflow", {"U": "ok", "E": "ko"})
rows2 = sprow("ST-007", "Import example workflows", {"U": "ok"}) + sprow("ST-008", "Menu popup shows every page", {"E": "ok"}) + sprow("ST-009", "Test a connection", {})
panel = f'''<div style="width:400px;border-left:1px solid #d4d4d8;display:flex;flex-direction:column;background:#fff">
<div style="display:flex;align-items:center;gap:8px;padding:10px 12px;border-bottom:1px solid #e4e4e7">
<img src="icon.svg" width="20"><b style="flex:1">San Acceptance</b><span class="g"></span><span class="lang" style="font-size:11px"><span class="on">EN</span><span>ID</span></span></div>
<div style="padding:8px 12px;background:#eff6ff;border-bottom:1px solid #bfdbfe;font-size:13px;display:flex;align-items:center;gap:6px">
<span style="color:#2563eb">●</span><b>Running E2E 5/9</b><span class="muted">· <span class="fail">1 fail</span> · 3 pending</span><a style="margin-left:auto;color:#2563eb">Open run ↗</a></div>
<div style="padding:10px 12px;border-bottom:1px solid #e4e4e7">
<div style="display:flex;align-items:center;gap:6px"><span class="b proposed mono">ST</span><b>San Tower</b><span class="muted" style="margin-left:auto">matched <span class="mono">127.0.0.1:5173/*</span></span></div>
<div style="margin-top:10px;background:#f4f4f5;border-radius:8px;padding:8px 10px;display:flex;align-items:center;gap:8px;font-size:13px">
<span>●</span><div style="flex:1"><b>Test session #8</b><div class="muted">started at your first mark, 11:02 · <span class="mono">cb9c7a6</span> · 4 of 24 marked</div></div><span class="btn sm">End</span></div>
<div style="display:flex;gap:6px;margin-top:10px;flex-wrap:wrap"><span class="b" style="background:#18181b;color:#fff">All 24</span><span class="b proposed">Not tested 20</span><span class="b proposed">Failing 2</span></div>
<div style="display:flex;gap:4px;margin-top:8px;align-items:center"><span class="muted" style="margin-right:4px">Tags</span>{tag("editor")}{tag("schedule")}{tag("connections")}</div></div>
<div style="overflow:hidden;flex:1">{rows1}
<div style="border:2px solid #18181b;border-radius:10px;margin:8px;padding:12px">
<div style="display:flex;align-items:center;gap:8px"><span class="mono"><b>ST-006</b></span><b style="flex:1;font-size:13px">Pause and resume a workflow</b><span class="b built">built</span></div>
<div style="margin-top:4px">{tag("schedule")}</div>
<div style="font-size:12.5px;margin-top:8px;line-height:1.5"><span class="muted">Situation</span> A workflow is switched on<br><span class="muted">Action</span> Press Pause in the workflow list<br><span class="muted">Expected</span> No new run starts until Resume</div>
<div style="display:flex;gap:6px;margin-top:10px"><span class="btn green" style="flex:1;justify-content:center">✓ Pass</span><span class="btn" style="flex:1;justify-content:center;color:#dc2626">✗ Fail</span><span class="btn" style="flex:1;justify-content:center">Skip</span></div>
<div class="input" style="margin-top:8px;height:46px">Note (optional)…</div>
<div style="display:flex;gap:8px;margin-top:8px;align-items:center"><div class="shot" style="width:72px;height:46px"></div><span class="btn sm">Screenshot tab</span><span style="flex:1"></span><span class="btn sm p">Save</span></div></div>
{rows2}</div>
<div style="padding:10px 12px;border-top:1px solid #e4e4e7;font-size:13px"><a>Open the full page ↗</a></div></div>'''
fakeapp = '''<div style="flex:1;background:#f4f4f5;display:flex;flex-direction:column">
<div style="background:#dee1e6;padding:8px 12px;display:flex;gap:8px;align-items:center">
<div style="background:#fff;border-radius:8px 8px 0 0;padding:6px 14px;font-size:12px">San Tower — the app under test</div><span style="flex:1"></span>
<span style="position:relative"><img src="icon.svg" width="18"><span style="position:absolute;right:-10px;bottom:-5px;background:#2563eb;color:#fff;font-size:9px;font-weight:700;border-radius:4px;padding:0 3px">5/9</span></span></div>
<div style="background:#fff;padding:8px 14px;font-size:12px;color:#52525b;border-bottom:1px solid #e4e4e7" class="mono">127.0.0.1:5173/workflows</div>
<div style="flex:1;display:flex;flex-direction:column;align-items:center;justify-content:center;color:#a1a1aa;font-size:15px;gap:8px">San Tower, the app you are testing
<span style="font-size:12px">toolbar badge: blue 5/9 while a run goes, red failing count after</span></div></div>'''
page("6_sidepanel", '<div class="app">' + fakeapp + panel + "</div>", 1140, 820)

package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// designExample is the scenario file from docs/design.md.
const designExample = `---
id: SA-004
title: Run the automated tests from the page
status: built
tags: [runs, smoke]
---

## Situation
A project has test commands and its folder exists.

## Action
The user presses Run tests on the project page.

## Expected result
Each scenario shows pass or fail with the commit, and failures keep their output.

## Decisions
- 2026-12-04 agreed → built: Built with live progress over a server stream.
- 2026-12-03 proposed → agreed: The server runs the project's test commands.
- 2026-12-03 created
`

// handEdited has text the server does not understand in every place.
const handEdited = `---
id: SA-007
title: Attach a screenshot of the tab
status: agreed
tags:
  - side panel
owner: san        # an unknown key with a comment
---
Some words before the first section.

## Situation
The side panel is open.
  * with an indented list

## Notes
An unknown section, kept as it is.

## Action
Press Screenshot tab.

## Decisions
A hand-written line that is not an entry.
- 2026-12-05 agreed → agreed? not a real change
- 2026-12-02 proposed -> agreed: ascii arrow
  continued on the next line
- someone's undated remark

## Links
- https://example.com
`

func TestParseDesignExample(t *testing.T) {
	t.Run("SA-005 read the design's example file", testParseDesignExample)
}

func testParseDesignExample(t *testing.T) {
	s, err := Parse([]byte(designExample))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "SA-004" || s.Title != "Run the automated tests from the page" || s.Status != Built {
		t.Errorf("frontmatter: %q %q %q", s.ID, s.Title, s.Status)
	}
	if strings.Join(s.Tags, ",") != "runs,smoke" {
		t.Errorf("tags = %v", s.Tags)
	}
	if s.Situation != "A project has test commands and its folder exists." || s.Action != "The user presses Run tests on the project page." ||
		!strings.HasPrefix(s.Expected, "Each scenario shows pass or fail") {
		t.Errorf("sections: %q / %q / %q", s.Situation, s.Action, s.Expected)
	}
	want := []Decision{
		{Date: "2026-12-04", From: Agreed, To: Built, Note: "Built with live progress over a server stream."},
		{Date: "2026-12-03", From: Proposed, To: Agreed, Note: "The server runs the project's test commands."},
		{Date: "2026-12-03", Note: "created"},
	}
	if len(s.Decisions) != len(want) {
		t.Fatalf("decisions = %+v", s.Decisions)
	}
	for i, w := range want {
		d := s.Decisions[i]
		if d.Date != w.Date || d.From != w.From || d.To != w.To || d.Note != w.Note {
			t.Errorf("decision %d = %+v, want %+v", i, d, w)
		}
	}
	// Unchanged, it renders byte for byte.
	if got := string(s.Bytes()); got != designExample {
		t.Errorf("round trip changed the file:\n%s", got)
	}
}

func TestRoundTripKeepsUnknownText(t *testing.T) {
	t.Run("SA-005 a rewrite keeps unknown text", testRoundTripKeepsUnknownText)
}

func testRoundTripKeepsUnknownText(t *testing.T) {
	for _, crlf := range []bool{false, true} {
		text := handEdited
		if crlf {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		s, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(s.Bytes()); got != text {
			t.Fatalf("crlf=%v: unchanged round trip differs:\n%q", crlf, got)
		}
		if strings.Join(s.Tags, ",") != "side panel" || s.Expected != "" {
			t.Errorf("tags %v expected %q", s.Tags, s.Expected)
		}
		if len(s.Decisions) != 3 || s.Decisions[1].From != Proposed || s.Decisions[1].Note != "ascii arrow continued on the next line" || s.Decisions[2].Date != "" {
			t.Errorf("decisions = %+v", s.Decisions)
		}
		// agreed → agreed? is not a status change: kept as a note.
		if s.Decisions[0].From != "" {
			t.Errorf("first decision parsed as a change: %+v", s.Decisions[0])
		}

		// Change everything the server knows about.
		if _, err := s.SetStatus(Built, "Done in the panel.", "2026-12-06"); err != nil {
			t.Fatal(err)
		}
		s.Title = "Attach screenshots of the tab"
		s.Tags = []string{"side panel", "smoke"}
		s.Action = "Press Screenshot tab twice."
		s.Expected = "Both shots are attached."
		got := string(s.Bytes())
		if crlf != strings.Contains(got, "\r\n") || (crlf && strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n")) {
			t.Errorf("crlf=%v: line endings not kept", crlf)
		}
		got = strings.ReplaceAll(got, "\r\n", "\n")
		for _, keep := range []string{
			"tags:\n  - side panel\n  - smoke\nowner: san        # an unknown key with a comment\n",
			"---\nSome words before the first section.\n\n## Situation\nThe side panel is open.\n  * with an indented list\n\n## Notes\nAn unknown section, kept as it is.\n\n## Action\nPress Screenshot tab twice.\n\n",
			"## Expected result\nBoth shots are attached.\n\n## Decisions\nA hand-written line that is not an entry.\n- 2026-12-06 agreed → built: Done in the panel.\n- 2026-12-05 agreed → agreed? not a real change\n",
			"  continued on the next line\n- someone's undated remark\n\n## Links\n- https://example.com\n",
			"title: Attach screenshots of the tab\n",
			"status: built\n",
		} {
			if !strings.Contains(got, keep) {
				t.Errorf("crlf=%v: missing %q in\n%s", crlf, keep, got)
			}
		}
		// It reads back the same.
		back, err := Parse([]byte(got))
		if err != nil {
			t.Fatal(err)
		}
		if back.Title != s.Title || back.Status != Built || strings.Join(back.Tags, ",") != "side panel,smoke" || back.Expected != s.Expected {
			t.Errorf("read back: %+v", back)
		}
		if back.Decisions[0].To != Built || back.Decisions[0].Note != "Done in the panel." {
			t.Errorf("newest decision = %+v", back.Decisions[0])
		}
	}
}

func TestParseErrors(t *testing.T) {
	for name, text := range map[string]string{
		"no frontmatter": "# Title\n",
		"not closed":     "---\nid: SA-001\n",
		"bad yaml":       "---\nid: [\n---\n",
		"list":           "---\n- a\n---\n",
	} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	// Tags as a comma list, and a file ending right after the frontmatter.
	s, err := Parse([]byte("---\nid: SA-001\ntitle: x\nstatus: proposed\ntags: a, b ,a\n---"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(s.Tags, "|") != "a|b" {
		t.Errorf("tags = %q", s.Tags)
	}
}

func TestCreateListFindNextID(t *testing.T) {
	t.Run("SA-004 the next free ID", testCreateListFindNextID)
}

func testCreateListFindNextID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acceptance")
	if id, err := NextID(dir, "SA"); err != nil || id != "SA-001" {
		t.Fatalf("NextID in a missing folder = %q %v", id, err)
	}
	s, err := Create(dir, "SA", New{
		Title: "Run the automated tests from the page", Tags: []string{"runs", "smoke", "runs"},
		Situation: "A project has test commands and its folder exists.",
		Action:    "The user presses Run tests on the project page.",
		Expected:  "Each scenario shows pass or fail with the commit, and failures keep their output.",
	}, "2026-12-03")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(s.File)
	want := strings.Replace(designExample, "SA-004", "SA-001", 1)
	want = strings.Replace(want, "status: built", "status: proposed", 1)
	want = want[:strings.Index(want, "- 2026-12-04")] + "- 2026-12-03 created\n"
	if string(data) != want {
		t.Errorf("new file:\n%s\nwant:\n%s", data, want)
	}

	// Files that are not scenarios, a gap and a higher number by name.
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Scenarios\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "SA-009.md"), []byte("---\ntitle: Named by file\nstatus: agreed\n---\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "broken.md"), []byte("---\nid: [\n---\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "dup.md"), []byte("---\nid: SA-001\ntitle: dup\nstatus: agreed\n---\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "OT-050.md"), []byte("---\nid: OT-050\ntitle: other prefix\nstatus: agreed\n---\n"), 0o644)
	if id, _ := NextID(dir, "SA"); id != "SA-010" {
		t.Errorf("NextID = %s, want SA-010", id)
	}
	list, problems, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range list {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "OT-050,SA-001,SA-009" {
		t.Errorf("ids = %v", ids)
	}
	if len(problems) != 2 {
		t.Errorf("problems = %v", problems)
	}
	got, err := Find(dir, "SA-009")
	if err != nil || got.Title != "Named by file" {
		t.Fatalf("Find SA-009 = %+v %v", got, err)
	}
	if _, err := Find(dir, "SA-404"); err == nil {
		t.Error("found SA-404")
	}

	// Edit and save, then read again.
	got.Situation = "Added later."
	if err := got.AddDecision("A note.", "2026-12-07"); err != nil {
		t.Fatal(err)
	}
	if err := got.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := Find(dir, "SA-009")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != "SA-009" || again.Situation != "Added later." || len(again.Decisions) != 1 || again.Decisions[0].Note != "A note." {
		t.Errorf("after save: %+v", again)
	}
	text, _ := os.ReadFile(again.File)
	if !strings.Contains(string(text), "id: SA-009\n") || !strings.Contains(string(text), "## Situation\nAdded later.\n\n## Decisions\n- 2026-12-07 A note.\n") {
		t.Errorf("saved file:\n%s", text)
	}
}

func TestCreateConcurrentIDs(t *testing.T) {
	t.Run("SA-004 two creates at once get two IDs", testCreateConcurrentIDs)
}

func testCreateConcurrentIDs(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Create(dir, "SA", New{Title: "x"}, "2026-12-03")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- s.ID
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		if seen[id] {
			t.Errorf("ID %s given twice", id)
		}
		seen[id] = true
	}
	if len(seen) != 8 {
		t.Errorf("%d IDs", len(seen))
	}
}

func TestSetStatusAndDecisions(t *testing.T) {
	t.Run("SA-006 a status change is logged", testSetStatusAndDecisions)
}

func testSetStatusAndDecisions(t *testing.T) {
	s, _ := Parse([]byte(designExample))
	if ok, err := s.SetStatus("built", "", "2026-12-08"); ok || err != nil {
		t.Errorf("same status: %v %v", ok, err)
	}
	if _, err := s.SetStatus("done", "", "2026-12-08"); err == nil {
		t.Error("accepted status done")
	}
	if err := s.AddDecision("  ", "2026-12-08"); err == nil {
		t.Error("accepted an empty note")
	}
	s.SetStatus("Approved", "", "2026-12-08")
	s.AddDecision("Shipped\nin v1.", "2026-12-09")
	got := string(s.Bytes())
	if !strings.Contains(got, "## Decisions\n- 2026-12-09 Shipped in v1.\n- 2026-12-08 built → approved\n- 2026-12-04 agreed → built") {
		t.Errorf("log order:\n%s", got)
	}
	if s.Decisions[0].Note != "Shipped in v1." || s.Decisions[1].To != Approved {
		t.Errorf("decisions = %+v", s.Decisions[:2])
	}
}

func TestCompareIDs(t *testing.T) {
	t.Run("SA-004 IDs sort by number", testCompareIDs)
}

func testCompareIDs(t *testing.T) {
	if CompareIDs("SA-9", "SA-10") >= 0 || CompareIDs("SA-010", "SA-9") <= 0 || CompareIDs("AB-5", "SA-1") >= 0 {
		t.Error("order wrong")
	}
	if p, n, ok := SplitID("SA-0042"); !ok || p != "SA" || n != 42 {
		t.Errorf("SplitID = %s %d %v", p, n, ok)
	}
	if _, _, ok := SplitID("sa-1"); ok {
		t.Error("lower-case prefix accepted")
	}
	if FormatID("SA", 7) != "SA-007" || FormatID("SA", 1234) != "SA-1234" {
		t.Error("FormatID")
	}
}

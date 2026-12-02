package scan

import "testing"

const gitleaksJSON = `[{"RuleID":"aws-access-token","Description":"AWS Access Key","File":"/tmp/work/app/config.py","StartLine":2,"Secret":"REDACTED"},
{"RuleID":"generic-api-key","Description":"Generic API Key","File":"old/legacy.py","StartLine":9,"Secret":"REDACTED"}]`

const semgrepJSON = `{"results":[
 {"check_id":"python.lang.security.audit.eval-detected.eval-detected","path":"app/util.py","start":{"line":7},"extra":{"message":"Detected eval(). This is dangerous.\nMore text","severity":"WARNING"}},
 {"check_id":"python.flask.security.injection.sql.sql-injection","path":"app/db.py","start":{"line":3},"extra":{"message":"SQL injection","severity":"ERROR"}}],"errors":[]}`

func TestParseGitleaks(t *testing.T) {
	f, err := ParseGitleaks([]byte(gitleaksJSON))
	if err != nil || len(f) != 2 || f[0].File != "app/config.py" || f[0].Severity != "high" || f[0].Source != "gitleaks" {
		t.Fatalf("%+v %v", f, err)
	}
	if f, err := ParseGitleaks([]byte("null")); err != nil || f != nil {
		t.Fatal("null report means no leaks")
	}
	if _, err := ParseGitleaks([]byte("not json")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestParseSemgrep(t *testing.T) {
	f, err := ParseSemgrep([]byte(semgrepJSON))
	if err != nil || len(f) != 2 {
		t.Fatalf("%+v %v", f, err)
	}
	if f[0].Rule != "semgrep:eval-detected" || f[0].Severity != "medium" || f[0].Message != "Detected eval(). This is dangerous." {
		t.Fatalf("%+v", f[0])
	}
	if f[1].Severity != "high" {
		t.Fatalf("ERROR should map to high: %+v", f[1])
	}
}

func TestChangedLinesAndMerge(t *testing.T) {
	files, _, _ := ParseDiff(sample) // adds app/db.py lines 11 and 12
	gl, _ := ParseGitleaks([]byte(`[{"RuleID":"generic-api-key","Description":"API key","File":"app/db.py","StartLine":12},{"RuleID":"x","Description":"old","File":"app/db.py","StartLine":1}]`))
	gl = OnChangedLines(gl, files)
	if len(gl) != 1 || gl[0].Line != 12 {
		t.Fatalf("pre-existing finding must be dropped: %+v", gl)
	}
	builtin := Scan(files)
	merged := Merge(builtin, gl)
	secrets := 0
	for _, f := range merged {
		if f.File == "app/db.py" && f.Line == 12 && f.Severity == "high" {
			secrets++
			if f.Source != "gitleaks" {
				t.Errorf("gitleaks should win the duplicate, got %s", f.Source)
			}
		}
	}
	if secrets != 1 {
		t.Fatalf("secret on line 12 should appear once, got %d in %+v", secrets, merged)
	}
}

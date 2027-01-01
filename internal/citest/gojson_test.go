package citest

import (
	"encoding/json"
	"strings"
	"testing"
)

const testModulePath = "github.com/peterjokumsen/ci-reporting"

func testJSONLine(t *testing.T, action, pkg, test string) string {
	t.Helper()
	event := map[string]any{"Time": "2027-01-01T00:00:00Z", "Action": action, "Package": testModulePath + "/" + pkg}
	if test != "" {
		event["Test"] = test
	}
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGoTestJSONMergePreservesFailuresAndSubtestsAndRejectsMalformed(t *testing.T) {
	t.Parallel()
	assignments := []Assignment{
		{Package: "pkg/a", Test: "TestA", Lane: LaneUnit, Shard: "1"},
		{Package: "pkg/a", Test: "TestB", Lane: LaneUnit, Shard: "1"},
	}
	stream := strings.Join([]string{
		testJSONLine(t, "start", "pkg/a", ""),
		testJSONLine(t, "run", "pkg/a", "TestA"),
		testJSONLine(t, "run", "pkg/a", "TestA/sub"),
		testJSONLine(t, "pass", "pkg/a", "TestA/sub"),
		testJSONLine(t, "pass", "pkg/a", "TestA"),
		testJSONLine(t, "run", "pkg/a", "TestB"),
		testJSONLine(t, "fail", "pkg/a", "TestB"),
		testJSONLine(t, "fail", "pkg/a", ""),
	}, "\n") + "\n"
	if _, err := ValidateShardJSON([]byte(stream), assignments); err != nil {
		t.Fatalf("valid stream rejected: %v", err)
	}
	merged, err := MergeGoTestJSONStreams([][]byte{[]byte(stream)})
	if err != nil {
		t.Fatal(err)
	}
	for _, preserved := range []string{"TestA/sub", `"Action":"fail"`, `"Test":"TestB"`} {
		if !strings.Contains(string(merged), preserved) {
			t.Fatalf("merged stream lost %q:\n%s", preserved, merged)
		}
	}
	for name, data := range map[string]string{
		"missing test":    testJSONLine(t, "pass", "pkg/a", "TestA") + "\n",
		"unassigned test": testJSONLine(t, "pass", "pkg/a", "TestA") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestB") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestC") + "\n",
		"duplicate test":  testJSONLine(t, "pass", "pkg/a", "TestA") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestA") + "\n" + testJSONLine(t, "pass", "pkg/a", "TestB") + "\n",
		"malformed json":  "not-json\n",
		"empty stream":    "",
	} {
		if _, err := ValidateShardJSON([]byte(data), assignments); err == nil {
			t.Errorf("%s: expected JSON validation failure", name)
		}
	}
	if _, err := MergeGoTestJSONStreams([][]byte{[]byte("not-json\n")}); err == nil {
		t.Fatal("malformed JSON merge should fail")
	}
	if _, err := MergeGoTestJSONStreams(nil); err == nil {
		t.Fatal("empty stream list should fail")
	}
	if _, err := MergeGoTestJSONStreams([][]byte{[]byte("\n")}); err == nil {
		t.Fatal("blank JSON merge should fail")
	}
}

func TestGoTestJSONValidationRejectsMissingPackageAndNoTerminalResults(t *testing.T) {
	t.Parallel()
	for name, data := range map[string]string{
		"terminal without package": `{"Action":"pass","Test":"TestA"}` + "\n",
		"no terminal results":      `{"Action":"run","Package":"p","Test":"TestA"}` + "\n",
		"malformed json":           `{bad` + "\n",
	} {
		if _, err := ValidateGoTestJSONStream([]byte(data)); err == nil {
			t.Errorf("%s: ValidateGoTestJSONStream should fail", name)
		}
	}
}

package version

import "testing"

func TestStringUsesInjectedVersionThenFallback(t *testing.T) {
	original := Version
	t.Cleanup(func() { Version = original })

	Version = "1.2.3"
	if got := String(); got != "v1.2.3" {
		t.Fatalf("String() = %q, want v1.2.3", got)
	}
	Version = "v2.0.0-rc.1"
	if got := String(); got != "v2.0.0-rc.1" {
		t.Fatalf("String() = %q, want v2.0.0-rc.1", got)
	}
	Version = ""
	if got := String(); got != FallbackVersion {
		t.Fatalf("String() = %q, want fallback %q", got, FallbackVersion)
	}
}

func TestMajorExtractsSemverMajor(t *testing.T) {
	for input, want := range map[string]string{
		"v0.1.0":       "0",
		"1.2.3":        "1",
		"v10.4.5-rc.1": "10",
	} {
		got, ok := Major(input)
		if !ok || got != want {
			t.Errorf("Major(%q) = %q, %v; want %q, true", input, got, ok, want)
		}
	}
	for _, input := range []string{"", "dev", "vnext.1"} {
		if _, ok := Major(input); ok {
			t.Errorf("Major(%q) should be invalid", input)
		}
	}
}

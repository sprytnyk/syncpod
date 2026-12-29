package controller

import "testing"

func TestNameSetting(t *testing.T) {
	for _, args := range [][]string{
		{"rename", "Blue", "ipod"}, {"rename", "-n", "Blue", "ipod"},
		{"settings", "name=", "ipod"}, {"settings", "name=Red", "name=Blue", "ipod"},
		{"settings", "--verify", "name=Blue", "ipod"},
	} {
		if _, err := parseOptions(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	got, err := parseOptions([]string{"settings", "-n", "--verbose", "--", "name=iPod Blue", "-mount"})
	if err != nil || got.cmd.name != "settings" || got.changes.Name != "iPod Blue" || got.ipod != "-mount" || !got.dryRun || !got.verbose {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = parseOptions([]string{"rename", "ipod"})
	if err != nil || got != (options{source: "rename", ipod: "ipod"}) {
		t.Fatalf("%+v %v", got, err)
	}
}

package repository

import (
	"bytes"
	"flag"
	"io"
	"os"
	"os/exec"
	"testing"
)

func TestConcurrentSync(t *testing.T) {
	if flag.Arg(0) == "hold-lock" {
		backends := Backends{ITunesDB: OpenITunesDB}
		repo, err := backends.openTest(flag.Arg(1), flag.Arg(2), nil)
		must(t, err)
		defer repo.Close()
		_, err = os.Stdout.WriteString("ready")
		must(t, err)
		_, err = io.Copy(io.Discard, os.Stdin)
		must(t, err)
		return
	}

	source, dir := testMusic(t), newDevice(t)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestConcurrentSync$", "--", "hold-lock", source.Name(), dir.Name())
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	must(t, err)
	output, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() {
		input.Close()
		if cmd.ProcessState == nil {
			cmd.Wait()
		}
	}()
	var ready [5]byte
	_, err = io.ReadFull(output, ready[:])
	must(t, err)
	if string(ready[:]) != "ready" {
		t.Fatalf("unexpected child output %q", ready)
	}
	for _, flags := range [][]string{nil, {"--dry-run"}} {
		var out, stderr bytes.Buffer
		code := runSync(t, source, dir, &out, &stderr, flags...)
		if code != 1 || out.Len() != 0 || stderr.String() != "syncpod: error: already running\n" {
			t.Fatalf("flags %v: exit %d, stdout %q, stderr %q", flags, code, out.String(), stderr.String())
		}
	}
	if _, err := dir.Lstat(syncpodDir); !os.IsNotExist(err) {
		t.Fatalf("blocked sync touched the device: %v", err)
	}
	must(t, cmd.Process.Kill())
	if err := cmd.Wait(); err == nil {
		t.Fatal("expected interrupted process")
	}
	mustSync(t, source, dir, io.Discard, io.Discard, "--dry-run")
	mustSync(t, source, dir, io.Discard, io.Discard)
}

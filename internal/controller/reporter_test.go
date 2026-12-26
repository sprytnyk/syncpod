package controller

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"syncpod/internal/service"
)

func TestVerbosePreview(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out, stderr bytes.Buffer
	r := reporter{out: &out, stderr: &stderr, verbose: true, dryRun: true}
	r.Library("my\niPod", 12)
	r.Skipped("old.mp3")
	r.Failed("bad\r.mp3", errors.New("broken\nframe"))
	r.Warning(errors.New("read cache"))
	r.Space(1<<29, 3<<30)
	r.Preview(service.Transfer{Source: "new.mp3"})
	r.Preview(service.Transfer{Source: "retry.mp3", Reused: true})
	r.Summary(2, 1, 1)

	want := "12 tracks on my�iPod\n" +
		"Skipped old.mp3 (duplicate)\n" +
		"0.500 GiB needed, 3.00 GiB free\n" +
		"Would add new.mp3\nWould reuse retry.mp3\n" +
		"Dry run: would add 2, skipped 1, failed 1\n"
	if out.String() != want || stderr.String() != "Failed bad�.mp3: broken�frame\nCould not read cache\n" {
		t.Fatalf("stdout %q, stderr %q", out.String(), stderr.String())
	}
}

func TestProgressOutput(t *testing.T) {
	for _, tc := range []struct {
		name            string
		inline, verbose bool
		want            string
	}{
		{"terminal", true, false, "\rCopied 0/1\rReused 1/1\rVerified 1/1\n"},
		{"redirected", false, false, "Copied 0/1\nReused 1/1\nVerified 1/1\n"},
		{"verbose", false, true, "Copied 0/1\nReused 1/1 song.mp3 -> A.MP3\nVerified 1/1 song.mp3 -> A.MP3\nBackup db.bak\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			r := reporter{out: &out, inline: tc.inline, verbose: tc.verbose}
			if err := r.Progress(service.Copied, 0, 1, service.Transfer{}); err != nil {
				t.Fatal(err)
			}
			track := service.Transfer{Source: "song.mp3", Destination: "A.MP3", Reused: true}
			for _, action := range []service.Action{service.Reused, service.Verified} {
				if err := r.Progress(action, 1, 1, track); err != nil {
					t.Fatal(err)
				}
			}
			r.Backup("db.bak")
			r.Summary(1, 0, 0)
			if out.String() != tc.want+"Added 1, skipped 0, failed 0\n" {
				t.Fatalf("output %q", out.String())
			}
		})
	}
}

func TestInlineProgressWriteFailure(t *testing.T) {
	reader, writer := io.Pipe()
	reader.Close()
	r := reporter{out: writer, inline: true}
	if err := r.Progress(service.Copied, 0, 1, service.Transfer{}); !errors.Is(err, io.ErrClosedPipe) || r.progressStarted {
		t.Fatalf("progress started=%v, error=%v", r.progressStarted, err)
	}
}

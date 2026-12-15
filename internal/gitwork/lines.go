package gitwork

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
)

type LineChanges struct {
	Added, Deleted int
}

// ChangedLines uses the same merge base as OCR range mode. Git quotes
// pathnames containing newlines or tabs and reports binary files as "- -".
func ChangedLines(ctx context.Context, dir, from, head string) (LineChanges, error) {
	cmd := exec.CommandContext(ctx, "git", "diff", "--numstat", "--no-ext-diff", "--no-textconv", "--find-renames", "--merge-base", from, head, "--")
	cmd.Dir = dir
	raw, err := cmd.Output()
	if err != nil {
		return LineChanges{}, fmt.Errorf("count changed lines: %w", err)
	}
	var changes LineChanges
	for row := range bytes.Lines(raw) {
		fields := bytes.SplitN(row, []byte{'\t'}, 3)
		if len(fields) != 3 {
			return LineChanges{}, fmt.Errorf("invalid git numstat row")
		}
		if string(fields[0]) == "-" && string(fields[1]) == "-" {
			continue
		}
		added, errA := strconv.Atoi(string(fields[0]))
		deleted, errD := strconv.Atoi(string(fields[1]))
		if errA != nil || errD != nil || added < 0 || deleted < 0 {
			return LineChanges{}, fmt.Errorf("invalid git numstat counts")
		}
		changes.Added += added
		changes.Deleted += deleted
	}
	return changes, nil
}

package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Environment of the two phases of cmd/itrun: CTXFLOW_IT_PHASE is "parallel" while every package runs at once and
// "serial" in the final phase; CTXFLOW_IT_SERIAL_LIST is the file where the parallel phase records the skipped cases.
const (
	phaseEnv      = "CTXFLOW_IT_PHASE"
	serialListEnv = "CTXFLOW_IT_SERIAL_LIST"
)

// Serial marks a case whose assertion depends on the speed of the machine (a time bound): under cmd/itrun it is skipped
// in the parallel phase, which loads the machine with every package, and run alone in the serial phase that follows.
// Without itrun (a direct `go test`) it does nothing and the case runs normally. Call it first in the case.
func Serial(t testing.TB) {
	t.Helper()
	if os.Getenv(phaseEnv) != "parallel" {
		return
	}
	if list := os.Getenv(serialListEnv); list != "" {
		dir, err := os.Getwd()
		if err != nil {
			t.Fatalf("serial: %v", err)
		}
		if err := appendLine(list, fmt.Sprintf("%s\t%s\n", dir, t.Name())); err != nil {
			t.Fatalf("serial: %v", err)
		}
	}
	t.Skip("serial case: it runs alone in the serial phase of itrun")
}

// appendLine appends text to the file at path (one small write, so concurrent packages do not interleave).
func appendLine(path, text string) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(filepath.Base(path), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

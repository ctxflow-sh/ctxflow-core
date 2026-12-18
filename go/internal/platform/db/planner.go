package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Setting is one planner or executor setting a reader may change for the length of its transaction. The set is
// closed: a Setting only comes from the constructors below, so no free-form `set local` string exists.
type Setting struct {
	name  string
	value *string // nil resets the setting to its default
}

func setting(name, value string) Setting { return Setting{name: name, value: &value} }

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// StatementTimeout caps every statement of the transaction.
func StatementTimeout(d time.Duration) Setting {
	return setting("statement_timeout", strconv.FormatInt(d.Milliseconds(), 10)+"ms")
}

// NestedLoops turns the nested loop join on or off (enable_nestloop).
func NestedLoops(on bool) Setting { return setting("enable_nestloop", onOff(on)) }

// JIT turns just-in-time compilation on or off.
func JIT(on bool) Setting { return setting("jit", onOff(on)) }

// WorkMem sets work_mem, in megabytes.
func WorkMem(mb int) Setting { return setting("work_mem", strconv.Itoa(mb)+"MB") }

// CustomPlans makes every statement of the transaction be planned with its own parameter values
// (plan_cache_mode = force_custom_plan). A read with optional filters (`@x IS NULL OR col = @x`) must run in it:
// Postgres may switch a prepared statement to a generic plan after a few runs, and a generic plan cannot narrow on a
// filter whose value it does not know (measured: 1.7 ms became 55 s in the statement-caching exec mode).
func CustomPlans() Setting { return setting("plan_cache_mode", "force_custom_plan") }

// Reset returns a Setting that puts the same setting back to its default.
func (s Setting) Reset() Setting { return Setting{name: s.name} }

// SetLocal applies settings for the rest of the transaction (set_config with is_local = true), in one statement.
// They end with the transaction (or the savepoint), so they cannot leak to a pooled connection.
func (t TenantTx) SetLocal(ctx context.Context, settings ...Setting) error {
	if len(settings) == 0 {
		return nil
	}
	if t.s.done.Load() {
		return ErrClosed
	}
	parts := make([]string, 0, len(settings))
	args := make([]any, 0, 2*len(settings))
	for i, s := range settings {
		if s.name == "" {
			return errors.New("db: zero Setting")
		}
		parts = append(parts, fmt.Sprintf("set_config($%d, $%d, true)", 2*i+1, 2*i+2))
		args = append(args, s.name, s.value)
	}
	if _, err := t.s.tx.Exec(ctx, "select "+strings.Join(parts, ", "), args...); err != nil {
		return fmt.Errorf("db: set local: %w", err)
	}
	return nil
}

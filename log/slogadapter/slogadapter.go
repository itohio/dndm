// Package slogadapter lets a *slog.Logger serve as a dndm.Logger. It is the only
// dndm package that imports log/slog, so only programs that import it link slog.
package slogadapter

import (
	"log/slog"

	"github.com/itohio/dndm"
)

// New returns a dndm.Logger that writes to l. A nil l logs to slog.Default().
func New(l *slog.Logger) dndm.Logger {
	if l == nil {
		l = slog.Default()
	}
	return adapter{l}
}

type adapter struct{ l *slog.Logger }

func (a adapter) Debug(msg string, kv ...any) { a.l.Debug(msg, kv...) }
func (a adapter) Info(msg string, kv ...any)  { a.l.Info(msg, kv...) }
func (a adapter) Warn(msg string, kv ...any)  { a.l.Warn(msg, kv...) }
func (a adapter) Error(msg string, kv ...any) { a.l.Error(msg, kv...) }
func (a adapter) With(kv ...any) dndm.Logger  { return adapter{a.l.With(kv...)} }

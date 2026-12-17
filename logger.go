package dndm

// Logger is the logging dependency of dndm, handed in through WithLogger or an
//
// The default is NopLogger. For log/slog, import dndm/log/slogadapter.
//
// kv is alternating keys and values, as in log/slog. Calls are made on lifecycle
// events (link, unlink, dial, listen, wrapper close), never per message, so boxing the
// arguments costs nothing on the data path even when the logger is a no-op.
type Logger interface {
	Debug(msg string, kv ...any)
	Info(msg string, kv ...any)
	Warn(msg string, kv ...any)
	Error(msg string, kv ...any)
	// With returns a Logger that adds kv to every record.
	With(kv ...any) Logger
}

// NopLogger returns a Logger that discards everything. It is a zero-size value with
// no state, so it is free to hold and to call.
func NopLogger() Logger { return nopLogger{} }

type nopLogger struct{}

func (nopLogger) Debug(string, ...any) {}
func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Warn(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}
func (nopLogger) With(...any) Logger   { return nopLogger{} }

package wire

func (Config) String() string     { return "wire.Config{redacted}" }
func (c Config) GoString() string { return c.String() }

// MarshalJSON keeps connection and authentication secrets out of structured logs.
func (Config) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }

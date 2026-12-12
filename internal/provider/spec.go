package provider

// Spec describes one provider's fixed, compile-time identity. None of these
// values can be changed from configuration: a user may only override the
// credential itself through providers.<name>.auth.
type Spec struct {
	// Name is the canonical identifier. It is used as the config key, the
	// --provider value, the JSON "provider" field and cache keys alike.
	Name string
	// EnvKey is the conventional environment variable holding the credential.
	// Empty means the provider needs none.
	EnvKey string
	// CredentialDesc explains what kind of credential the provider expects, so
	// a "no credentials found" error can tell the user what to supply.
	CredentialDesc string
	// DefaultPath locates the credential file written by the upstream CLI, or
	// returns "" when there is none. It is a convenience fallback only: the file
	// is read when it exists, and its absence is not an error. Nil means the
	// provider has no conventional location.
	DefaultPath func() string
}

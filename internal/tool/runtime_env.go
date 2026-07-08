package tool

import "context"

type runtimeEnvKey struct{}

// ContextWithRuntimeEnv attaches request-scoped environment variables that
// shell commands should receive without mutating process-wide environment.
func ContextWithRuntimeEnv(ctx context.Context, env map[string]string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	copied := make(map[string]string, len(env))
	for key, value := range env {
		if key != "" && value != "" {
			copied[key] = value
		}
	}
	if len(copied) == 0 {
		return ctx
	}
	return context.WithValue(ctx, runtimeEnvKey{}, copied)
}

// RuntimeEnvFromContext returns request-scoped environment variables for tools.
func RuntimeEnvFromContext(ctx context.Context) map[string]string {
	env, _ := ctx.Value(runtimeEnvKey{}).(map[string]string)
	return env
}

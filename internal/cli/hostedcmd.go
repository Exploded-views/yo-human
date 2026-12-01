package cli

import "time"

// hostedTimeout is how long post, item, reply and call wait for the bus; answers adds its wait.
var hostedTimeout = 10 * time.Second

// timeoutFor is the request timeout for a call whose arguments are args.
func timeoutFor(map[string]any) time.Duration { return 0 }

func cmdHosted(e *env, _ []string) int { return ExitInternal }

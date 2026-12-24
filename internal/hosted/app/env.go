package app

// Env turns a lookup such as os.LookupEnv into the environment that Run and LoadConfig read.
func Env(lookup func(string) (string, bool)) func(string) string {
	return func(name string) string {
		v, _ := lookup(name)
		return v
	}
}

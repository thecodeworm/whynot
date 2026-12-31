package main

import "regexp"

// Docker 29 says "docker API" where older versions say "Docker daemon", and has
// its own words for a socket that is not there.
var (
	dockerDown   = regexp.MustCompile(`Cannot connect to the Docker daemon at |failed to connect to the docker API at unix://`)
	dockerDenied = regexp.MustCompile(`(?i)permission denied while trying to connect to the docker (?:daemon socket|API) at unix://`)
)

// dockerClue explains a Docker command that could not reach Docker.
func dockerClue(output string) string {
	switch {
	case dockerDenied.MatchString(output):
		return "this account may not use Docker. If it was just added to the `docker` group, that counts only after a new login. " +
			"That group can do anything root can, so only add an account you would trust with root."
	case dockerDown.MatchString(output):
		return "Docker is not running here, or your terminal reaches it in another place, through `DOCKER_HOST` or a Docker context."
	}
	return ""
}

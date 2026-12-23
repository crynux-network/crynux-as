package modelid

import "regexp"

var huggingFaceModelIDPattern = regexp.MustCompile(
	`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?(/[a-z0-9]([a-z0-9._-]*[a-z0-9])?)*$`,
)

func Valid(id string) bool { return huggingFaceModelIDPattern.MatchString(id) }

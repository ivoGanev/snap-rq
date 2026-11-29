package commands

import (
	"fmt"
	"strings"
)

// Quote puts a name in the quotes the History panel shows.
func Quote(name string) string { return "“" + name + "”" }

// Count is "1 request" or "3 requests".
func Count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Subject names what a step changed: the one thing by its name, otherwise
// how many there were.
func Subject(names []string, one, many string) string {
	if len(names) == 1 && strings.TrimSpace(names[0]) != "" {
		return Quote(names[0])
	}
	return Count(len(names), one, many)
}

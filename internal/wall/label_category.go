package wall

import (
	"hash/fnv"
	"strconv"
	"strings"
)

// labelCategory gives namespaced labels a stable, bounded visual palette.
// It never changes a label value or grants access.
func labelCategory(label string) string {
	prefix, _, ok := strings.Cut(label, ":")
	if !ok || prefix == "" {
		return ""
	}
	switch strings.ToLower(prefix) {
	case "project":
		return "category-0"
	case "agent":
		return "category-1"
	case "outcome":
		return "category-2"
	case "priority":
		return "category-3"
	case "kind":
		return "category-4"
	case "source":
		return "category-5"
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(prefix)))
	return "category-" + strconv.Itoa(int(h.Sum32()%6))
}

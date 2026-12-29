//go:build !linux && !darwin

package wall

// Published server builds are Linux. Fail closed on a platform without a
// verified free-space probe rather than silently accepting unbounded transfers.
func diskAvailable(string) (string, int64, error) { return "", 0, errAttachmentDisk }

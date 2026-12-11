package webclient

import "fmt"

// GetPlatformVersion returns the Platform Manager version from GET /info, for example "16.0.2". The
// client asks once and remembers the answer; a failure is not remembered.
func (c *Client) GetPlatformVersion() (string, error) {
	c.platformVersionMu.Lock()
	defer c.platformVersionMu.Unlock()
	if c.platformVersion != "" {
		return c.platformVersion, nil
	}
	var info struct {
		Version string `json:"version"`
	}
	if err := c.RequestAndMap("GET", fmt.Sprintf("%s/info", c.ApiURL), nil, nil, &info); err != nil {
		return "", err
	}
	c.platformVersion = info.Version
	return info.Version, nil
}

// PlatformVersionAtLeast reports whether a Platform Manager version, as GET /info returns it (for
// example "16.0.3" or "16.1.0-SNAPSHOT"), is major.minor or later. A version it cannot read counts as
// older.
func PlatformVersionAtLeast(version string, major, minor int) bool {
	var gotMajor, gotMinor int
	if _, err := fmt.Sscanf(version, "%d.%d", &gotMajor, &gotMinor); err != nil {
		return false
	}
	return gotMajor > major || gotMajor == major && gotMinor >= minor
}

// UsesRuntimes reports whether Platform Manager serves the runtimes of every type on /runtimes: from
// 16.1, released as 17.0.0. An older one has only the endpoints of each type. Early 16.1 SNAPSHOT
// builds have only those too, but this cannot tell them apart and answers true.
func (c *Client) UsesRuntimes() (bool, error) {
	version, err := c.GetPlatformVersion()
	if err != nil {
		// Not wrapped: a caller must not take a GET /info that answers 404 for a resource that is gone.
		return false, fmt.Errorf("cannot read the Platform Manager version: %v", err)
	}
	return PlatformVersionAtLeast(version, 16, 1), nil
}

//go:build testbuild

package auth

import "os"

// googleAddresses are the addresses of Google, or those of the stand-in provider at CTXFLOW_TEST_SOCIAL_URL (test
// build only).
func googleAddresses() (authAndToken [2]string, userInfo string) {
	base := os.Getenv("CTXFLOW_TEST_SOCIAL_URL")
	if base == "" {
		return googleEndpoint, googleUserInfoURL
	}
	return [2]string{base + "/google/authorize", base + "/google/token"}, base + "/google/userinfo"
}

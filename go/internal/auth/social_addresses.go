//go:build !testbuild

package auth

// googleAddresses are the authorization and exchange addresses of Google and the one of the profile.
func googleAddresses() (authAndToken [2]string, userInfo string) {
	return googleEndpoint, googleUserInfoURL
}

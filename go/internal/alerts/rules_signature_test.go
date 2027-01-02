package alerts

import (
	"maps"
	"testing"
	"time"
)

// The signing vector of the Standard Webhooks reference libraries
// (https://github.com/standard-webhooks/standard-webhooks/tree/main/libraries).
func TestSignatureHeaders(t *testing.T) {
	const id = "msg_p5jXN8AQM9LWM0D4loKWxJek"
	want := map[string]string{
		"webhook-id":        id,
		"webhook-timestamp": "1614265330",
		"webhook-signature": "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=",
	}
	for _, secret := range []string{"whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"} {
		got, err := signatureHeaders(secret, id, time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`))
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, want) {
			t.Errorf("headers with %s = %v, want %v", secret, got, want)
		}
	}
}

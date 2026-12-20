// Command licensestub runs the license-server stub as a process, for the e2e suite. It prints one JSON line
// {"port","controlPort","kid","publicKey"} on stdout when it is ready and stops on SIGINT or SIGTERM.
//
// Usage: licensestub [-port 0] [-control-port 0] [-private-key <base64url PKCS#8 DER>]
package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/licensestub"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "licensestub:", err)
		os.Exit(1)
	}
}

func run() error {
	port := flag.Int("port", 0, "port of /v1/activate and /v1/renew (0: free)")
	controlPort := flag.Int("control-port", 0, "port of the control API (0: free)")
	privateKey := flag.String("private-key", "", "Ed25519 private key, base64url PKCS#8 DER (default: a fresh key)")
	flag.Parse()
	key, err := parseKey(*privateKey)
	if err != nil {
		return err
	}
	stub, err := licensestub.New(*port, *controlPort, key)
	if err != nil {
		return err
	}
	defer stub.Close()
	line, err := json.Marshal(map[string]any{
		"port": stub.Port(), "controlPort": stub.ControlPort(), "kid": stub.KeyID(), "publicKey": stub.PublicKey(),
	})
	if err != nil {
		return err
	}
	fmt.Println(string(line))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	return nil
}

// parseKey decodes the -private-key flag; an empty value gives nil, which makes the stub generate a key.
func parseKey(s string) (ed25519.PrivateKey, error) {
	if s == "" {
		return nil, nil
	}
	// Padded or not, URL or standard alphabet.
	norm := strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimRight(s, "="))
	der, err := base64.RawURLEncoding.DecodeString(norm)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not an Ed25519 key")
	}
	return key, nil
}

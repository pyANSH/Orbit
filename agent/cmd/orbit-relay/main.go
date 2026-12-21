// SPDX-License-Identifier: GPL-3.0-or-later

// Command orbit-relay forwards end-to-end encrypted pushes from Orbit PCs to Orbit's iPhone app through Apple's
// push service (APNs). It is a preview (docs/spikes/IOS-PUSH.md, docs/PROTOCOL.md 44): it never sees what a push
// says, which PC sent it or who the user is, only a pair address, the phone's APNs token and ciphertext.
//
// The maintainer runs none. Anyone who builds the app under their own Apple Developer account can run one with their
// key:
//
//	orbit-relay -listen :8443 -cert fullchain.pem -tls-key privkey.pem \
//	    -team ABCDE12345 -key-id XYZ9876543 -p8 AuthKey_XYZ9876543.p8 -topic dev.example.orbit -data relay.json
//
// Without -cert it serves plain HTTP for a TLS reverse proxy in front (PCs only talk to an https:// relay).
// -dry-run logs pushes instead of sending them, to try the PC side without an Apple key.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8480", "address to listen on")
	cert := flag.String("cert", "", "TLS certificate (PEM); empty = plain HTTP behind a TLS proxy")
	tlsKey := flag.String("tls-key", "", "TLS private key (PEM)")
	team := flag.String("team", "", "Apple Developer Team ID")
	keyID := flag.String("key-id", "", "APNs auth key ID")
	p8 := flag.String("p8", "", "APNs auth key file (AuthKey_<id>.p8)")
	topic := flag.String("topic", "", "the iPhone app's bundle id")
	data := flag.String("data", "orbit-relay.json", "where registrations are kept")
	dry := flag.Bool("dry-run", false, "log pushes instead of sending them to APNs")
	flag.Parse()

	if *topic == "" {
		log.Fatal("-topic (the app's bundle id) is required")
	}
	var sender Sender = LogSender{}
	if !*dry {
		if *team == "" || *keyID == "" || *p8 == "" {
			log.Fatal("-team, -key-id and -p8 are required (or -dry-run)")
		}
		if err := CheckKeyFile(*p8); err != nil {
			log.Fatal(err)
		}
		b, err := os.ReadFile(*p8)
		if err != nil {
			log.Fatal(err)
		}
		k, err := LoadP8(b)
		if err != nil {
			log.Fatalf("%s: %v", *p8, err)
		}
		sender = NewAPNs(*team, *keyID, k)
	}
	rl := &Relay{Topic: *topic, Sender: sender, Path: *data, Limits: DefaultLimits}
	if err := rl.Load(); err != nil {
		log.Fatalf("%s: %v", *data, err)
	}
	srv := &http.Server{Addr: *listen, Handler: rl, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	stopped := make(chan struct{})
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		close(stopped)
	}()
	log.Printf("orbit-relay for %s on %s (dry run: %v)", *topic, *listen, *dry)
	var err error
	if *cert != "" {
		err = srv.ListenAndServeTLS(*cert, *tlsKey)
	} else {
		err = srv.ListenAndServe()
	}
	if !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-stopped
	if err := rl.Close(); err != nil { // saves are batched a second apart: write the last ones
		os.Exit(1)
	}
}

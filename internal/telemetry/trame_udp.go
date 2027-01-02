package telemetry

import (
	"context"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// StartTrameUDPListener écoute les paquets fire-and-forget émis par Trame ON_EVENT sur 127.0.0.1:9091
// et les persiste en append-only dans <dataDir>/trame_events.jsonl sans bloquer le moteur C.
func StartTrameUDPListener(ctx context.Context, dataDir string) {
	if dataDir == "" {
		dataDir = ".anubis_data"
	}
	_ = os.MkdirAll(dataDir, 0o755)
	logPath := filepath.Join(dataDir, "trame_events.jsonl")

	pc, err := net.ListenPacket("udp", "127.0.0.1:9091")
	if err != nil {
		log.Printf("[TrameUDP] Port 9091 indisponible (%v) — télémétrie UDP désactivée", err)
		return
	}

	go func() {
		<-ctx.Done()
		_ = pc.Close()
	}()

	go func() {
		buf := make([]byte, 2048)
		for {
			_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, _, err := pc.ReadFrom(buf)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				return
			}
			line := strings.TrimSpace(string(buf[:n]))
			if line == "" {
				continue
			}
			f, ferr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if ferr == nil {
				_, _ = f.WriteString(line + "\n")
				_ = f.Close()
			}
		}
	}()
}

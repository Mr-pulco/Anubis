package tts

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	trustedClientToken = "6A5AA1D4EAFF4E9FB37E23D68491D6F4"
	secMsGecVersion    = "1-143.0.3650.75"
	edgeHost           = "speech.platform.bing.com"
	edgeOrigin         = "chrome-extension://jdiccldimpdaibmpdkjnbmckianbfold"
	edgeUserAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0"
)

// Voice décrit une voix neurale disponible côté serveur.
type Voice struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Gender string `json:"gender"`
	Lang   string `json:"lang"`
}

// AvailableVoices liste les voix neurales disponibles pour tous les navigateurs.
func AvailableVoices() []Voice {
	return []Voice{
		{ID: "kokoro_anubis", Label: "Anubis (Kokoro Local · Masculin FR)", Gender: "male", Lang: "fr-FR"},
		{ID: "kokoro_george", Label: "George (Kokoro Local · Grave FR)", Gender: "male", Lang: "fr-FR"},
		{ID: "kokoro_siwis", Label: "Siwis (Kokoro Local · Féminin FR)", Gender: "female", Lang: "fr-FR"},
		{ID: "fr-FR-HenriNeural", Label: "Henri (Cloud Edge · Masculin FR)", Gender: "male", Lang: "fr-FR"},
		{ID: "fr-FR-RemyMultilingualNeural", Label: "Rémy (Cloud Edge · Polyglotte)", Gender: "male", Lang: "fr-FR"},
		{ID: "fr-CA-AntoineNeural", Label: "Antoine (Cloud Edge · Québec)", Gender: "male", Lang: "fr-CA"},
		{ID: "fr-CA-JeanNeural", Label: "Jean (Cloud Edge · Québec)", Gender: "male", Lang: "fr-CA"},
		{ID: "fr-CH-FabriceNeural", Label: "Fabrice (Cloud Edge · Suisse)", Gender: "male", Lang: "fr-CH"},
		{ID: "fr-FR-DeniseNeural", Label: "Denise (Cloud Edge · Féminin FR)", Gender: "female", Lang: "fr-FR"},
	}
}

func isAllowedVoice(id string) string {
	for _, v := range AvailableVoices() {
		if v.ID == id {
			return v.ID
		}
	}
	return "kokoro_anubis"
}

func generateUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:])
}

func generateSecMsGEC(now time.Time) string {
	const winEpoch int64 = 11644473600
	ticks := now.Unix() + winEpoch
	ticks -= ticks % 300
	ticks *= 10_000_000
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d%s", ticks, trustedClientToken)))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

var clockSkew time.Duration

func generateMUID() string {
	return strings.ToUpper(generateUUID())
}

const ttsWorkerScript = `
import asyncio, base64, io, json, os, sys
import edge_tts

kokoro_engine = None
kokoro_voices = {}
kokoro_model = os.environ.get("ANUBIS_KOKORO_MODEL", os.path.join(".anubis_data", "voices", "kokoro-v1.0.int8.onnx"))
kokoro_bin = os.environ.get("ANUBIS_KOKORO_VOICES", os.path.join(".anubis_data", "voices", "voices-v1.0.bin"))

if os.path.exists(kokoro_model) and os.path.exists(kokoro_bin):
    try:
        import soundfile as sf
        from kokoro_onnx import Kokoro
        kokoro_engine = Kokoro(kokoro_model, kokoro_bin)
        siwis = kokoro_engine.get_voice_style("ff_siwis")
        onyx = kokoro_engine.get_voice_style("am_onyx")
        george = kokoro_engine.get_voice_style("bm_george")
        kokoro_voices["kokoro_anubis"] = 0.65 * onyx + 0.35 * siwis
        kokoro_voices["kokoro_george"] = 0.70 * george + 0.30 * siwis
        kokoro_voices["kokoro_siwis"] = siwis
        # Warm-up ONNX Runtime
        kokoro_engine.create("Bonjour.", voice=kokoro_voices["kokoro_anubis"], speed=1.0, lang="fr-fr")
    except Exception:
        kokoro_engine = None

def parse_kokoro_speed(rate_str):
    try:
        val = int(str(rate_str).replace("%", "").replace("+", "").strip())
        return max(0.65, min(1.55, 1.0 + (val / 100.0)))
    except Exception:
        return 1.0

def parse_kokoro_pitch_factor(pitch_str):
    try:
        hz = int(str(pitch_str).replace("Hz", "").replace("hz", "").replace("+", "").strip())
        # -30Hz..+30Hz -> environ -3.5..+3.5 demi-tons
        semi = max(-4.5, min(4.5, hz / 8.0))
        return 2.0 ** (semi / 12.0)
    except Exception:
        return 1.0

def synth_kokoro(text, voice_id, rate_str, pitch_str):
    import numpy as np
    import soundfile as sf
    style = kokoro_voices.get(voice_id, kokoro_voices.get("kokoro_anubis"))
    base_speed = parse_kokoro_speed(rate_str)
    pf = parse_kokoro_pitch_factor(pitch_str)
    gen_speed = max(0.55, min(1.85, base_speed / pf))
    samples, sr = kokoro_engine.create(text, voice=style, speed=gen_speed, lang="fr-fr")
    if abs(pf - 1.0) > 0.01 and len(samples) > 16:
        new_len = max(16, int(round(len(samples) / pf)))
        x_old = np.linspace(0.0, 1.0, len(samples), endpoint=False)
        x_new = np.linspace(0.0, 1.0, new_len, endpoint=False)
        samples = np.interp(x_new, x_old, samples).astype(np.float32)
    buf = io.BytesIO()
    sf.write(buf, samples, sr, format="WAV", subtype="PCM_16")
    return buf.getvalue()

async def synth_edge(text, voice, rate, pitch):
    comm = edge_tts.Communicate(text, voice=voice, rate=rate, pitch=pitch)
    chunks = []
    async for msg in comm.stream():
        if msg["type"] == "audio":
            chunks.append(msg["data"])
    return b"".join(chunks)

async def main():
    sys.stdout.write(json.dumps({"ready": True, "kokoro": kokoro_engine is not None}) + "\n")
    sys.stdout.flush()
    loop = asyncio.get_running_loop()
    while True:
        line = await loop.run_in_executor(None, sys.stdin.readline)
        if not line:
            break
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
            v = req["voice"]
            if v.startswith("kokoro_") and kokoro_engine is not None:
                wav = await loop.run_in_executor(None, synth_kokoro, req["text"], v, req["rate"], req["pitch"])
                sys.stdout.write(json.dumps({"data": base64.b64encode(wav).decode("ascii"), "mime": "audio/wav"}) + "\n")
            else:
                if v.startswith("kokoro_"):
                    v = "fr-FR-HenriNeural"
                mp3 = await synth_edge(req["text"], v, req["rate"], req["pitch"])
                sys.stdout.write(json.dumps({"data": base64.b64encode(mp3).decode("ascii"), "mime": "audio/mpeg"}) + "\n")
        except Exception as e:
            sys.stdout.write(json.dumps({"error": str(e)}) + "\n")
        sys.stdout.flush()

asyncio.run(main())
`

type persistentTTS struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	ready  bool
}

var defaultTTSWorker = &persistentTTS{}

func (w *persistentTTS) ensureStarted(ctx context.Context) error {
	if w.ready && w.cmd != nil && w.cmd.ProcessState == nil {
		return nil
	}
	py := "python"
	if _, err := exec.LookPath(py); err != nil {
		if _, err2 := exec.LookPath("py"); err2 == nil {
			py = "py"
		} else {
			return errors.New("python introuvable")
		}
	}
	args := []string{"-u", "-c", ttsWorkerScript}
	if py == "py" {
		args = append([]string{"-3"}, args...)
	}
	cmd := exec.Command(py, args...)
	env := append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	if modelPath, voicesPath := findKokoroPaths(); modelPath != "" && voicesPath != "" {
		env = append(env, "ANUBIS_KOKORO_MODEL="+modelPath, "ANUBIS_KOKORO_VOICES="+voicesPath)
	}
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	br := bufio.NewReaderSize(stdoutPipe, 256*1024)
	readyCh := make(chan error, 1)
	go func() {
		line, err := br.ReadString('\n')
		if err != nil {
			readyCh <- err
			return
		}
		var r struct {
			Ready bool `json:"ready"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil || !r.Ready {
			readyCh <- errors.New("tts worker init failed")
			return
		}
		readyCh <- nil
	}()
	select {
	case err := <-readyCh:
		if err != nil {
			_ = cmd.Process.Kill()
			return err
		}
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return ctx.Err()
	case <-time.After(25 * time.Second):
		_ = cmd.Process.Kill()
		return errors.New("timeout init tts worker")
	}
	w.cmd = cmd
	w.stdin = stdin
	w.stdout = br
	w.ready = true
	return nil
}

func (w *persistentTTS) synth(ctx context.Context, text, voiceID, rate, pitch string) ([]byte, string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.ensureStarted(ctx); err != nil {
		return nil, "", err
	}
	reqLine, _ := json.Marshal(map[string]string{
		"text":  text,
		"voice": voiceID,
		"rate":  rate,
		"pitch": pitch,
	})
	if _, err := w.stdin.Write(append(reqLine, '\n')); err != nil {
		w.ready = false
		return nil, "", err
	}
	type respT struct {
		Data  string `json:"data"`
		Mime  string `json:"mime"`
		Error string `json:"error"`
	}
	resCh := make(chan respT, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := w.stdout.ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		var r respT
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			errCh <- err
			return
		}
		resCh <- r
	}()
	select {
	case err := <-errCh:
		w.ready = false
		return nil, "", err
	case r := <-resCh:
		if r.Error != "" {
			return nil, "", errors.New(r.Error)
		}
		b, err := base64.StdEncoding.DecodeString(r.Data)
		if r.Mime == "" {
			r.Mime = "audio/mpeg"
		}
		return b, r.Mime, err
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
}

func findKokoroPaths() (string, string) {
	relModel := filepath.Join(".anubis_data", "voices", "kokoro-v1.0.int8.onnx")
	relVoices := filepath.Join(".anubis_data", "voices", "voices-v1.0.bin")
	if _, err := os.Stat(relModel); err == nil {
		if _, err2 := os.Stat(relVoices); err2 == nil {
			return relModel, relVoices
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		m := filepath.Join(dir, relModel)
		v := filepath.Join(dir, relVoices)
		if _, err := os.Stat(m); err == nil {
			if _, err2 := os.Stat(v); err2 == nil {
				return m, v
			}
		}
	}
	return "", ""
}

// Warmup pré-démarre le worker Python TTS en arrière-plan pour supprimer la latence du 1er appel.
func Warmup(ctx context.Context) {
	defaultTTSWorker.mu.Lock()
	defer defaultTTSWorker.mu.Unlock()
	_ = defaultTTSWorker.ensureStarted(ctx)
}

// Synthesize génère un flux audio (MP3) avec les paramètres fournis.
func Synthesize(ctx context.Context, text, voiceID, rate, pitch string) ([]byte, error) {
	data, _, err := SynthesizeWithMIME(ctx, text, voiceID, rate, pitch)
	return data, err
}

// SynthesizeWithMIME génère un flux audio (WAV local Piper ou MP3 Edge) et retourne son type MIME.
func SynthesizeWithMIME(ctx context.Context, text, voiceID, rate, pitch string) ([]byte, string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, "", errors.New("texte vide")
	}
	if len([]rune(text)) > 2000 {
		runes := []rune(text)
		text = string(runes[:2000])
	}
	voiceID = isAllowedVoice(voiceID)
	if rate == "" {
		rate = "+0%"
	}
	if pitch == "" {
		pitch = "+0Hz"
	}

	if audio, mime, err := defaultTTSWorker.synth(ctx, text, voiceID, rate, pitch); err == nil && len(audio) > 0 {
		return audio, mime, nil
	}

	edgeID := voiceID
	if strings.HasPrefix(edgeID, "kokoro_") {
		edgeID = "fr-FR-HenriNeural"
	}
	if mp3, err := synthesizeViaEdgeTTSCLI(ctx, text, edgeID, rate, pitch); err == nil && len(mp3) > 0 {
		return mp3, "audio/mpeg", nil
	}

	mp3, skew, err := synthesizeOnce(ctx, text, edgeID, rate, pitch, clockSkew)
	if err != nil && skew != nil {
		clockSkew = *skew
		mp3, _, err = synthesizeOnce(ctx, text, edgeID, rate, pitch, clockSkew)
	}
	return mp3, "audio/mpeg", err
}

func synthesizeViaEdgeTTSCLI(ctx context.Context, text, voiceID, rate, pitch string) ([]byte, error) {
	tmp, err := os.CreateTemp("", "anubis-tts-*.mp3")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	args := []string{
		"-m", "edge_tts",
		"--voice", voiceID,
		"--rate=" + rate,
		"--pitch=" + pitch,
		"--text", text,
		"--write-media", tmpPath,
	}

	var cmd *exec.Cmd
	if _, err := exec.LookPath("python"); err == nil {
		cmd = exec.CommandContext(ctx, "python", args...)
	} else if _, err := exec.LookPath("py"); err == nil {
		cmd = exec.CommandContext(ctx, "py", append([]string{"-3"}, args...)...)
	} else {
		return nil, errors.New("python introuvable")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("edge_tts: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("mp3 vide")
	}
	return data, nil
}

func synthesizeOnce(ctx context.Context, text, voiceID, rate, pitch string, skew time.Duration) ([]byte, *time.Duration, error) {
	connID := generateUUID()
	secGEC := generateSecMsGEC(time.Now().UTC().Add(skew))
	path := fmt.Sprintf("/consumer/speech/synthesize/readaloud/edge/v1?TrustedClientToken=%s&Sec-MS-GEC=%s&Sec-MS-GEC-Version=%s&ConnectionId=%s",
		trustedClientToken, secGEC, secMsGecVersion, connID)

	dialer := &net.Dialer{Timeout: 8 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", edgeHost+":443")
	if err != nil {
		return nil, nil, fmt.Errorf("dial tts: %w", err)
	}
	tlsConn := tls.Client(rawConn, &tls.Config{ServerName: edgeHost, MinVersion: tls.VersionTLS12})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		return nil, nil, fmt.Errorf("tls tts: %w", err)
	}
	defer tlsConn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = tlsConn.SetDeadline(deadline)
	} else {
		_ = tlsConn.SetDeadline(time.Now().Add(20 * time.Second))
	}

	var keyBytes [16]byte
	_, _ = rand.Read(keyBytes[:])
	wsKey := base64.StdEncoding.EncodeToString(keyBytes[:])

	req := fmt.Sprintf(
		"GET %s HTTP/1.1\r\n"+
			"Host: %s\r\n"+
			"Upgrade: websocket\r\n"+
			"Connection: Upgrade\r\n"+
			"Sec-WebSocket-Key: %s\r\n"+
			"Sec-WebSocket-Version: 13\r\n"+
			"Origin: %s\r\n"+
			"User-Agent: %s\r\n"+
			"Cookie: muid=%s;\r\n"+
			"Pragma: no-cache\r\n"+
			"Cache-Control: no-cache\r\n\r\n",
		path, edgeHost, wsKey, edgeOrigin, edgeUserAgent, generateMUID(),
	)
	if _, err := io.WriteString(tlsConn, req); err != nil {
		return nil, nil, fmt.Errorf("ws upgrade write: %w", err)
	}

	br := bufio.NewReader(tlsConn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("ws upgrade read: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		if resp.StatusCode == http.StatusForbidden {
			if dateStr := resp.Header.Get("Date"); dateStr != "" {
				if srvTime, perr := http.ParseTime(dateStr); perr == nil {
					newSkew := srvTime.Sub(time.Now().UTC())
					return nil, &newSkew, fmt.Errorf("ws upgrade status %d (skew=%s)", resp.StatusCode, newSkew)
				}
			}
		}
		return nil, nil, fmt.Errorf("ws upgrade status %d", resp.StatusCode)
	}

	ts := time.Now().UTC().Add(skew).Format("Mon Jan 02 2006 15:04:05 GMT+0000 (Coordinated Universal Time)")
	cfgMsg := fmt.Sprintf(
		"X-Timestamp:%s\r\nContent-Type:application/json; charset=utf-8\r\nPath:speech.config\r\n\r\n"+
			`{"context":{"synthesis":{"audio":{"metadataoptions":{"sentenceBoundaryEnabled":"false","wordBoundaryEnabled":"false"},"outputFormat":"audio-24khz-48kbitrate-mono-mp3"}}}}`,
		ts,
	)
	if err := writeWSFrame(tlsConn, 0x1, []byte(cfgMsg)); err != nil {
		return nil, nil, err
	}

	reqID := generateUUID()
	ssml := fmt.Sprintf(
		"<speak version='1.0' xmlns='http://www.w3.org/2001/10/synthesis' xml:lang='fr-FR'>"+
			"<voice name='%s'><prosody pitch='%s' rate='%s' volume='+0%%'>%s</prosody></voice></speak>",
		voiceID, html.EscapeString(pitch), html.EscapeString(rate), html.EscapeString(text),
	)
	ssmlMsg := fmt.Sprintf(
		"X-RequestId:%s\r\nContent-Type:application/ssml+xml\r\nX-Timestamp:%sZ\r\nPath:ssml\r\n\r\n%s",
		reqID, time.Now().UTC().Add(skew).Format("2006-01-02T15:04:05.000"), ssml,
	)
	if err := writeWSFrame(tlsConn, 0x1, []byte(ssmlMsg)); err != nil {
		return nil, nil, err
	}

	var audio bytes.Buffer
	for {
		opcode, payload, err := readWSFrame(br)
		if err != nil {
			if audio.Len() > 0 && errors.Is(err, io.EOF) {
				break
			}
			return nil, nil, err
		}
		switch opcode {
		case 0x1: // texte
			if bytes.Contains(payload, []byte("Path:turn.end")) {
				return audio.Bytes(), nil, nil
			}
		case 0x2: // binaire audio
			if len(payload) < 2 {
				continue
			}
			hdrLen := int(binary.BigEndian.Uint16(payload[:2]))
			if len(payload) < 2+hdrLen {
				continue
			}
			hdr := payload[2 : 2+hdrLen]
			if bytes.Contains(hdr, []byte("Path:audio")) {
				audio.Write(payload[2+hdrLen:])
			}
		case 0x8: // close
			if audio.Len() > 0 {
				return audio.Bytes(), nil, nil
			}
			return nil, nil, errors.New("websocket fermé sans audio")
		case 0x9: // ping -> pong
			_ = writeWSFrame(tlsConn, 0xA, payload)
		}
	}
	if audio.Len() == 0 {
		return nil, nil, errors.New("aucune donnée audio reçue")
	}
	return audio.Bytes(), nil, nil
}

func writeWSFrame(w io.Writer, opcode byte, payload []byte) error {
	var mask [4]byte
	_, _ = rand.Read(mask[:])

	var hdr bytes.Buffer
	hdr.WriteByte(0x80 | (opcode & 0x0f))

	n := len(payload)
	switch {
	case n <= 125:
		hdr.WriteByte(0x80 | byte(n))
	case n <= 65535:
		hdr.WriteByte(0x80 | 126)
		_ = binary.Write(&hdr, binary.BigEndian, uint16(n))
	default:
		hdr.WriteByte(0x80 | 127)
		_ = binary.Write(&hdr, binary.BigEndian, uint64(n))
	}
	hdr.Write(mask[:])

	masked := make([]byte, n)
	for i := range n {
		masked[i] = payload[i] ^ mask[i%4]
	}

	if _, err := w.Write(hdr.Bytes()); err != nil {
		return err
	}
	_, err := w.Write(masked)
	return err
}

func readWSFrame(r *bufio.Reader) (byte, []byte, error) {
	var full bytes.Buffer
	var firstOp byte
	for {
		b1, err := r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		b2, err := r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		fin := (b1 & 0x80) != 0
		op := b1 & 0x0f
		if op != 0 {
			firstOp = op
		}
		masked := (b2 & 0x80) != 0
		ln := uint64(b2 & 0x7f)
		if ln == 126 {
			var ext uint16
			if err := binary.Read(r, binary.BigEndian, &ext); err != nil {
				return 0, nil, err
			}
			ln = uint64(ext)
		} else if ln == 127 {
			if err := binary.Read(r, binary.BigEndian, &ln); err != nil {
				return 0, nil, err
			}
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(r, mask[:]); err != nil {
				return 0, nil, err
			}
		}
		if ln > 16*1024*1024 {
			return 0, nil, errors.New("frame websocket trop grande")
		}
		chunk := make([]byte, ln)
		if _, err := io.ReadFull(r, chunk); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range chunk {
				chunk[i] ^= mask[i%4]
			}
		}
		full.Write(chunk)
		if fin {
			return firstOp, full.Bytes(), nil
		}
	}
}

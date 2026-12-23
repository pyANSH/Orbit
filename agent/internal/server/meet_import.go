// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/voice"
)

// Importing a recording (PROTOCOL 66.1): a meeting or a test session recorded elsewhere (a phone's voice memo, a
// screen recording) becomes one of Orbit's recordings and is read, written up and handed over as one recorded here.
// The upload goes to Meetings/<date> <time> <title>/ (the date: the file's own, when the page sends it, else now) with
// a marker saying its kind and imported: true; the file is kept as source.<ext> and is deleted with the audio by the
// sweep. In the background its sound becomes audio-them.wav (16 kHz mono; everyone in it is "Them"), a video's
// frames at scene changes (at most one per importFrameGap) go to shots/ as a recording's screenshots, then it is
// read as Read again does (catchAgain), then come its notes (a test report for kind test) and its routines.
//
// A WAV file is decoded here (PCM 8/16/24/32-bit, 32/64-bit float). Anything else needs ffmpeg: on the PATH, else
// (Windows) in WSL ("wsl ffmpeg"). Until reading starts, the meetings list shows the step (meetingView.import).
//
//	POST /api/voice/meeting/import (local) multipart {file, title?, kind? (meeting|test), routine?, modified? (ms)}
//	  → 202 {id} at once (its folder's name); 400 for a format that needs ffmpeg when there is none

const (
	importMax         = 8 << 30
	importUpload      = 2 * time.Hour // how long an upload may take
	importFrameGap    = 10 * time.Second
	importFramesMost  = recShotsMax
	importNeedsFFmpeg = "This format needs ffmpeg. Install it, or add a .wav file."
)

// importVideo are the extensions that may hold pictures.
var importVideo = []string{"mp4", "mov", "mkv", "webm", "avi", "m4v", "wmv", "flv", "mpg", "mpeg", "ts", "3gp"}

// importFFmpeg is the command that runs ffmpeg (nil: none); tests replace it.
var importFFmpeg = findFFmpeg

func findFFmpeg() []string {
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return []string{p}
	}
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("wsl"); err == nil {
			if exec.Command(p, "--exec", "sh", "-c", "command -v ffmpeg").Run() == nil {
				return []string{p, "--exec", "ffmpeg"}
			}
		}
	}
	return nil
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/meeting/import", s.localOnly(s.voiceMeetingImport))
	})
}

// importView is an import's step for the meetings list: decoding, frames, failed (with why).
type importView struct {
	Step  string `json:"step"`
	Error string `json:"error,omitempty"`
}

// importWords are a step's words, in a reading pass's "words" (meetingView.reading).
var importWords = map[string]string{"decoding": "Decoding the recording", "frames": "Taking the video's pictures",
	"failed": "Couldn't import the recording"}

// imports are the imports not yet being read, by folder.
var imports = struct {
	sync.Mutex
	m map[string]importView
}{m: map[string]importView{}}

func importStep(dir, step, why string) {
	imports.Lock()
	if step == "" {
		delete(imports.m, dir)
	} else {
		imports.m[dir] = importView{Step: step, Error: why}
	}
	imports.Unlock()
}

// importOf is dir's import step (nil: none).
func importOf(dir string) *importView {
	imports.Lock()
	defer imports.Unlock()
	if v, ok := imports.m[dir]; ok {
		return &v
	}
	return nil
}

// importSources are the imported originals in dir (source.<ext>), deleted with the audio.
func importSources(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "source.") {
			out = append(out, e.Name())
		}
	}
	return out
}

var importExtRe = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

func (s *Server) voiceMeetingImport(w http.ResponseWriter, r *http.Request) {
	if !meetSupported() {
		writeErr(w, http.StatusBadRequest, "Reading a recording needs Windows, a Mac or Linux")
		return
	}
	// the server's 30 s read and write timeouts are for small requests: a recording of a few GB takes longer
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(importUpload))
	_ = rc.SetWriteDeadline(time.Now().Add(importUpload + time.Minute))
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "send the recording as multipart/form-data with a file")
		return
	}
	v := s.voice()
	base := recDataDir()
	if vt, verr := s.vaultOpen(); verr == nil {
		base = filepath.Join(vt.Root(), recMeetings)
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, recErr(err).Error())
		return
	}
	fields := map[string]string{}
	tmp, ext := "", ""
	defer func() {
		if tmp != "" {
			os.Remove(tmp)
		}
	}()
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "the upload broke off")
			return
		}
		name := p.FormName()
		if name == "file" && tmp == "" {
			ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(p.FileName()), "."))
			if !importExtRe.MatchString(ext) {
				ext = "bin"
			}
			if tmp, err = importSave(base, p); err != nil {
				if _, big := errors.AsType[*http.MaxBytesError](err); big {
					writeErr(w, http.StatusRequestEntityTooLarge, "The file is too big")
					return
				}
				writeErr(w, http.StatusBadRequest, "Couldn't save the file: "+recErr(err).Error())
				return
			}
			continue
		}
		if slices.Contains([]string{"title", "kind", "routine", "modified"}, name) {
			b, _ := io.ReadAll(io.LimitReader(p, 4<<10))
			fields[name] = strings.TrimSpace(string(b))
		}
	}
	kind := nonEmpty(fields["kind"], meetKindMeeting)
	routine := fields["routine"]
	switch {
	case tmp == "":
		writeErr(w, http.StatusBadRequest, "file is required")
		return
	case kind != meetKindMeeting && kind != meetKindTest:
		writeErr(w, http.StatusBadRequest, "kind must be meeting or test")
		return
	case routine != "" && routineByID(s.cfg.Get().MeetingRoutines, routine) == nil:
		writeErr(w, http.StatusBadRequest, "There's no such routine")
		return
	case ext != "wav" && importFFmpeg() == nil:
		if ok, _ := wavIs(tmp); !ok {
			writeErr(w, http.StatusBadRequest, importNeedsFFmpeg)
			return
		}
	}
	start := time.Now()
	if ms, err := strconv.ParseInt(fields["modified"], 10, 64); err == nil && ms > 0 && ms < start.UnixMilli() {
		start = time.UnixMilli(ms)
	}
	title := oneLine(fields["title"])
	if len([]rune(title)) > testTitleMost {
		title = string([]rune(title)[:testTitleMost])
	}
	ftitle := title
	if ftitle == "" {
		ftitle = map[string]string{meetKindMeeting: "Imported meeting", meetKindTest: "Test session"}[kind]
	}
	dir, _, err := v.recMakeFolder(start, ftitle)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, recErr(err).Error())
		return
	}
	mk := catchMark{Start: start.Format(time.RFC3339), Kind: kind, Imported: true, Routine: routine, Title: title,
		Added: time.Now().Format(time.RFC3339)}
	if err := markWrite(dir, mk, start); err != nil {
		os.RemoveAll(dir)
		writeErr(w, http.StatusInternalServerError, recErr(err).Error())
		return
	}
	src := filepath.Join(dir, "source."+ext)
	if err := os.Rename(tmp, src); err != nil {
		os.RemoveAll(dir)
		writeErr(w, http.StatusInternalServerError, recErr(err).Error())
		return
	}
	tmp = ""
	importStep(dir, "decoding", "")
	logf("voice: importing a recording (.%s)", ext)
	go v.importRun(dir, src, ext, start)
	writeJSON(w, http.StatusAccepted, map[string]string{"id": filepath.Base(dir)})
}

// importSave streams an upload into a hidden file in base.
func importSave(base string, p *multipart.Part) (string, error) {
	f, err := os.CreateTemp(base, ".import-*.part")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, p)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// importRun decodes an import, takes its video's frames and starts reading it.
func (v *voiceState) importRun(dir, src, ext string, start time.Time) {
	fail := func(why string) {
		importStep(dir, "failed", why)
		logf("voice: import failed: %s", why)
	}
	n, err := importAudio(dir, src)
	if err != nil {
		fail(err.Error())
		return
	}
	if n == 0 {
		fail("The file has no sound")
		return
	}
	if slices.Contains(importVideo, ext) && importFFmpeg() != nil {
		importStep(dir, "frames", "")
		if k, err := importFrames(dir, src, start); err != nil {
			logf("voice: import: couldn't take the video's pictures: %v", recErr(err))
		} else {
			logf("voice: import: %d pictures from the video", k)
		}
	}
	importStep(dir, "", "")
	if err := v.catchAgain(dir); err != nil {
		fail(err.Error())
	}
}

// importAudio makes audio-them.wav from src: samples written.
func importAudio(dir, src string) (int, error) {
	t, err := newWavTrack(dir, recThemFile)
	if err != nil {
		return 0, err
	}
	at := 0
	put := func(s []float32) error {
		err := t.write(at, s)
		at += len(s)
		return err
	}
	if ok, _ := wavIs(src); ok {
		err = wavDecode(src, put)
	} else if cmd := importFFmpeg(); cmd != nil {
		err = ffmpegAudio(cmd, src, put)
	} else {
		err = errors.New(importNeedsFFmpeg)
	}
	if err != nil {
		t.close(0)
		os.Remove(filepath.Join(dir, recThemFile))
		return 0, err
	}
	return at, t.close(0)
}

// ---- WAV --------------------------------------------------------------------------------------------------------

// wavIs: the file is a RIFF WAVE file.
func wavIs(p string) (bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var h [12]byte
	if _, err := io.ReadFull(f, h[:]); err != nil {
		return false, nil
	}
	return string(h[:4]) == "RIFF" && string(h[8:]) == "WAVE", nil
}

// wavFormat is a WAV file's fmt chunk, as far as decoding goes.
type wavFormat struct {
	float          bool
	channels, rate int
	bits           int
}

// wavDecode reads a WAV file as 16 kHz mono samples, handed to put in pieces.
func wavDecode(p string, put func([]float32) error) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return wavDecodeFrom(bufio.NewReaderSize(f, 256<<10), put)
}

var errWavFormat = errors.New("This WAV file's format isn't one Orbithread reads: convert it to 16-bit PCM, or install ffmpeg")

func wavDecodeFrom(r io.Reader, put func([]float32) error) error {
	var h [12]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || string(h[:4]) != "RIFF" || string(h[8:]) != "WAVE" {
		return errors.New("not a WAV file")
	}
	var ft *wavFormat
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			return errors.New("the WAV file has no sound data")
		}
		id, size := string(ch[:4]), int64(binary.LittleEndian.Uint32(ch[4:]))
		switch id {
		case "fmt ":
			if size < 16 || size > 1<<16 {
				return errWavFormat
			}
			b := make([]byte, size)
			if _, err := io.ReadFull(r, b); err != nil {
				return errWavFormat
			}
			if size%2 == 1 {
				io.CopyN(io.Discard, r, 1)
			}
			tag := binary.LittleEndian.Uint16(b)
			if tag == 0xFFFE && size >= 26 { // WAVE_FORMAT_EXTENSIBLE: the sub-format's first two bytes
				tag = binary.LittleEndian.Uint16(b[24:])
			}
			ft = &wavFormat{float: tag == 3, channels: int(binary.LittleEndian.Uint16(b[2:])),
				rate: int(binary.LittleEndian.Uint32(b[4:])), bits: int(binary.LittleEndian.Uint16(b[14:]))}
			ok := tag == 1 && slices.Contains([]int{8, 16, 24, 32}, ft.bits) || tag == 3 && (ft.bits == 32 || ft.bits == 64)
			if !ok || ft.channels < 1 || ft.channels > 32 || ft.rate < 1000 || ft.rate > 768000 {
				return errWavFormat
			}
		case "data":
			if ft == nil {
				return errWavFormat
			}
			if size == 0 || size == 0xFFFFFFFF { // a stream's header written before its length was known
				size = math.MaxInt64
			}
			return wavDataSamples(io.LimitReader(r, size), *ft, put)
		default:
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return errors.New("the WAV file has no sound data")
			}
		}
	}
}

// wavDataSamples decodes a data chunk: mixed down to mono and resampled to 16 kHz.
func wavDataSamples(r io.Reader, ft wavFormat, put func([]float32) error) error {
	bps := ft.bits / 8
	frame := bps * ft.channels
	buf := make([]byte, frame*4096)
	rs := newResampler(ft.rate, voice.Rate)
	mono := make([]float32, 0, 4096)
	for {
		n, err := io.ReadFull(r, buf)
		n -= n % frame
		mono = mono[:0]
		for i := 0; i < n; i += frame {
			var sum float64
			for c := 0; c < ft.channels; c++ {
				sum += wavSample(buf[i+c*bps:], ft)
			}
			mono = append(mono, float32(sum/float64(ft.channels)))
		}
		if out := rs.push(mono); len(out) > 0 {
			if perr := put(out); perr != nil {
				return perr
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if out := rs.end(); len(out) > 0 {
		return put(out)
	}
	return nil
}

// wavSample is one sample, -1..1.
func wavSample(b []byte, ft wavFormat) float64 {
	switch {
	case ft.float && ft.bits == 32:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	case ft.float:
		return math.Float64frombits(binary.LittleEndian.Uint64(b))
	case ft.bits == 8:
		return (float64(b[0]) - 128) / 128
	case ft.bits == 16:
		return float64(int16(binary.LittleEndian.Uint16(b))) / 32768
	case ft.bits == 24:
		v := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
		return float64(v) / (1 << 23)
	}
	return float64(int32(binary.LittleEndian.Uint32(b))) / (1 << 31)
}

// resampler turns a stream at rate in into one at rate out: each output sample the mean of the input samples in its
// span when going down, the straight line between the two around it when going up.
type resampler struct {
	in, out int64
	j       int64 // input samples seen
	k       int64 // output samples made
	sum     float64
	cnt     int
	prev    float32
	got     bool
}

func newResampler(in, out int) *resampler { return &resampler{in: int64(in), out: int64(out)} }

func (r *resampler) push(s []float32) []float32 {
	if r.in == r.out {
		return append([]float32(nil), s...)
	}
	var out []float32
	if r.in > r.out { // down: input sample j belongs to output j*out/in
		for _, x := range s {
			if b := r.j * r.out / r.in; b != r.k && r.cnt > 0 {
				out = append(out, float32(r.sum/float64(r.cnt)))
				r.k, r.sum, r.cnt = b, 0, 0
			}
			r.sum += float64(x)
			r.cnt++
			r.j++
		}
		return out
	}
	for _, x := range s { // up: output k sits at input position k*in/out; those in (j-1, j] are made with sample j
		if !r.got {
			r.prev, r.got = x, true
		}
		for r.k*r.in <= r.j*r.out {
			p := float64(r.k*r.in)/float64(r.out) - float64(r.j-1)
			out = append(out, r.prev+(x-r.prev)*float32(p))
			r.k++
		}
		r.prev = x
		r.j++
	}
	return out
}

// end is what is left at the end of the stream.
func (r *resampler) end() []float32 {
	if r.in > r.out && r.cnt > 0 {
		v := float32(r.sum / float64(r.cnt))
		r.sum, r.cnt = 0, 0
		return []float32{v}
	}
	return nil
}

// ---- ffmpeg -------------------------------------------------------------------------------------------------------

// ffmpegArg is a path as the ffmpeg in cmd sees it (WSL: /mnt/c/…).
func ffmpegArg(cmd []string, p string) string {
	if len(cmd) > 1 && strings.Contains(strings.ToLower(filepath.Base(cmd[0])), "wsl") {
		if w := wslPath(p); w != "" {
			return w
		}
	}
	return p
}

// ffmpegAudio decodes src with ffmpeg to 16 kHz mono PCM16, handed to put in pieces.
func ffmpegAudio(cmd []string, src string, put func([]float32) error) error {
	args := append(slices.Clone(cmd[1:]), "-nostdin", "-v", "error", "-i", ffmpegArg(cmd, src), "-vn", "-ac", "1",
		"-ar", strconv.Itoa(voice.Rate), "-f", "s16le", "-")
	c := exec.CommandContext(context.Background(), cmd[0], args...)
	hideCmd(c)
	var errb strings.Builder
	c.Stderr = &limitWriter{w: &errb, n: 4 << 10}
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(out, 256<<10)
	buf := make([]byte, 64<<10)
	samples := make([]float32, 0, 32<<10)
	var perr error
	for {
		n, rerr := io.ReadFull(r, buf)
		n -= n % 2
		samples = samples[:0]
		for i := 0; i < n; i += 2 {
			samples = append(samples, float32(int16(binary.LittleEndian.Uint16(buf[i:])))/32768)
		}
		if len(samples) > 0 && perr == nil {
			perr = put(samples)
		}
		if rerr != nil {
			break
		}
	}
	werr := c.Wait()
	switch {
	case perr != nil:
		return perr
	case werr != nil:
		msg := strings.TrimSpace(errb.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		return fmt.Errorf("ffmpeg couldn't read the file: %s", cutText(nonEmpty(msg, werr.Error()), 200))
	}
	return nil
}

// limitWriter keeps the first n bytes written to it.
type limitWriter struct {
	w *strings.Builder
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if room := l.n - l.w.Len(); room > 0 {
		l.w.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

var ptsTimeRe = regexp.MustCompile(`pts_time:\s*([0-9.]+)`)

// importFrames takes a video's frames at scene changes (and its first), at most one per importFrameGap, into shots/
// as 0001.jpg…, each file's time its moment in the recording (recLoad times screenshots by their files): how many.
func importFrames(dir, src string, start time.Time) (int, error) {
	cmd := importFFmpeg()
	if cmd == nil {
		return 0, errors.New(importNeedsFFmpeg)
	}
	tmp, err := os.MkdirTemp(dir, ".frames-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	vf := fmt.Sprintf(`select='eq(n\,0)+gt(scene\,0.3)',showinfo,scale='min(%d\,iw)':-2`, recShotWide)
	args := append(slices.Clone(cmd[1:]), "-nostdin", "-hide_banner", "-i", ffmpegArg(cmd, src), "-an", "-vf", vf,
		"-fps_mode", "vfr", "-q:v", "3", ffmpegArg(cmd, filepath.Join(tmp, "f%05d.jpg")))
	c := exec.Command(cmd[0], args...)
	hideCmd(c)
	errp, err := c.StderrPipe()
	if err != nil {
		return 0, err
	}
	if err := c.Start(); err != nil {
		return 0, err
	}
	var times []float64
	sc := bufio.NewScanner(errp)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if l := sc.Text(); strings.Contains(l, "Parsed_showinfo") {
			if m := ptsTimeRe.FindStringSubmatch(l); m != nil {
				t, _ := strconv.ParseFloat(m[1], 64)
				times = append(times, t)
			}
		}
	}
	if err := c.Wait(); err != nil && len(times) == 0 {
		return 0, nil // no video stream: a sound file with another extension
	}
	if err := os.MkdirAll(filepath.Join(dir, recShotsDir), 0o700); err != nil {
		return 0, err
	}
	kept, last := 0, -importFrameGap.Seconds()
	for i, t := range times {
		if t-last < importFrameGap.Seconds() || kept >= importFramesMost {
			continue
		}
		from := filepath.Join(tmp, fmt.Sprintf("f%05d.jpg", i+1))
		to := filepath.Join(dir, recShotsDir, fmt.Sprintf("%04d.jpg", kept+1))
		if err := os.Rename(from, to); err != nil {
			continue
		}
		at := start.Add(time.Duration(t * float64(time.Second)))
		_ = os.Chtimes(to, at, at)
		last = t
		kept++
	}
	return kept, nil
}

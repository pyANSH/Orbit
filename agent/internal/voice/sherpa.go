// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows || darwin || linux

package voice

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

// The sherpa-onnx C API (c-api.h, v2.0.3), called through its library (no cgo): the DLLs on Windows
// (sherpa_dll_windows.go), the dylibs on a Mac (sherpa_dylib_darwin.go), the .so files on Linux (sherpa_linux.go).
// The version is pinned by the download's SHA-256 (install.go), so the struct layouts below can't drift: they were
// read off c-api.h with a C compiler's offsetof. The structs hold only pointers, int32 and float, so the offsets are the same on Windows x64 and on a
// Mac's and Linux's arm64 and x86-64 (checked against the same header with an LP64 compiler).

var sherpa struct {
	once sync.Once
	err  error
	fn   map[string]uintptr
}

var sherpaFuncs = []string{
	"SherpaOnnxCreateOfflineRecognizer", "SherpaOnnxDestroyOfflineRecognizer", "SherpaOnnxCreateOfflineStream",
	"SherpaOnnxDestroyOfflineStream", "SherpaOnnxAcceptWaveformOffline", "SherpaOnnxDecodeOfflineStream",
	"SherpaOnnxOfflineStreamSetOption",
	"SherpaOnnxGetOfflineStreamResult", "SherpaOnnxDestroyOfflineRecognizerResult",
	"SherpaOnnxCreateVoiceActivityDetector", "SherpaOnnxDestroyVoiceActivityDetector",
	"SherpaOnnxVoiceActivityDetectorAcceptWaveform", "SherpaOnnxVoiceActivityDetectorEmpty",
	"SherpaOnnxVoiceActivityDetectorDetected", "SherpaOnnxVoiceActivityDetectorPop",
	"SherpaOnnxVoiceActivityDetectorReset",
	// speech generation (the natural voice, tts.go)
	"SherpaOnnxCreateOfflineTts", "SherpaOnnxDestroyOfflineTts", "SherpaOnnxOfflineTtsSampleRate",
	"SherpaOnnxOfflineTtsNumSpeakers", "SherpaOnnxOfflineTtsGenerateWithConfig", "SherpaOnnxDestroyOfflineTtsGeneratedAudio",
}

// Supported reports whether this build can run the models.
func Supported() bool { return true }

// goString copies the C string at p (not Go-managed).
func goString(p *byte) string {
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

// at is the C memory at p+off (not Go-managed).
func at(p uintptr, off uintptr) unsafe.Pointer {
	return unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&p)), off)
}

// SherpaOnnxOfflineRecognizerConfig: its size and the fields set here (the rest stay zero = the library's
// defaults). The Parakeet models run on one thread (Model.threads): with two, the runtime's second thread spins for
// about a third of a second after every reading, so a reading of 3 s cost about 0.43 s of CPU instead of 0.08 s
// (measured on an i7-13700KF), for 25 ms less wait; with continuous speech the whole listener took about 55% of a core
// with two threads and about 11% with one. That cost is per reading, and the light model reads many times a second
// while someone speaks. A Whisper model reads only a finished stretch (one reading per command or meeting stretch, one
// at a time: heavyGate in the server), so its four threads' spin after each is a fraction of a second of CPU once per
// stretch, against readings three times quicker than on one thread.
const (
	recSize            = 624
	recSampleRate      = 0  // feat_config.sample_rate   int32
	recFeatureDim      = 4  // feat_config.feature_dim   int32
	recTransEncoder    = 8  // model_config.transducer.encoder  char* (Parakeet 0.6B)
	recTransDecoder    = 16 // model_config.transducer.decoder  char*
	recTransJoiner     = 24 // model_config.transducer.joiner   char*
	recNemoCtcModel    = 40 // model_config.nemo_ctc.model  char* (the light model)
	recWhisperEncoder  = 48 // model_config.whisper.encoder   char*
	recWhisperDecoder  = 56 // model_config.whisper.decoder   char*
	recWhisperLanguage = 64 // model_config.whisper.language  char*
	recWhisperTask     = 72 // model_config.whisper.task      char*
	// model_config.whisper.tail_paddings, enable_token_timestamps and enable_segment_timestamps (int32 at 80, 84, 88)
	// stay 0: the library's defaults
	recTokens     = 104 // model_config.tokens       char*
	recNumThreads = 112 // model_config.num_threads  int32
	recProvider   = 120 // model_config.provider     char*
	recModelType  = 128 // model_config.model_type   char*
	recDecoding   = 528 // decoding_method           char*
	recMaxActive  = 536 // max_active_paths          int32
)

// whisperLongest is the most a Whisper model reads at once: it reads 30 s windows and drops what's beyond (sherpa-onnx
// keeps 29.5 s); a longer clip is read in pieces.
const whisperLongest = Rate * 28

// whisperTokens is the most words-and-punctuation pieces a Whisper reading may have per second of audio (the stream
// option max_tokens_per_second): the library's 6 cut "you can jiggery-pokery it around and make it work" (3.2 s) short
// of its last word on Windows; it only bounds a reading that loops on a phrase. Hindi takes several pieces a word in
// Whisper's vocabulary (Devanagari is split into bytes): 12 cut a 5 s Hindi sentence after two thirds of it, so a
// reading in Hindi and English has whisperTokensHindi (measured: up to about 18 a second for fast Hindi speech).
const (
	whisperTokens      = "12"
	whisperTokensHindi = "32"
)

// vadConfig is SherpaOnnxVadModelConfig (88 bytes).
type vadConfig struct {
	silero struct {
		model      *byte
		threshold  float32
		minSilence float32
		minSpeech  float32
		window     int32
		maxSpeech  float32
		_          [4]byte
	}
	sampleRate int32
	numThreads int32
	provider   *byte
	debug      int32
	_          [4]byte
	ten        [32]byte // SherpaOnnxTenVadModelConfig, unused
}

var _ [88 - unsafe.Sizeof(vadConfig{})]byte
var _ [unsafe.Sizeof(vadConfig{}) - 88]byte

// The voice detector's settings: speech starts after 0.1 s of it and ends after 0.4 s of quiet.
const (
	vadThreshold  = 0.5
	vadMinSilence = 0.4
	vadMinSpeech  = 0.1
	vadWindow     = 512
	vadMaxSpeech  = 30 // Session cuts long stretches itself
	vadBuffer     = 30 // seconds
)

// Engine is the loaded speech model. Safe for concurrent use: a Whisper reads clips side by side (SideBySide), the
// others one at a time.
type Engine struct {
	mu      sync.RWMutex // a reading holds it shared (SideBySide) or alone; Close alone
	rec     uintptr
	vad     string // the voice detector's model file ("" = none: a model of the catalogue other than the light one)
	longest int    // the most it reads at once (0 = any length)
	whisper bool
	hindi   bool // a multilingual Whisper: it can read Hindi (TranscribeLang)
}

// Load loads the runtime and the speech model (under a second; about 250 MB of memory).
func Load(p Paths) (*Engine, error) {
	if strings.ContainsRune(p.Model+p.Tokens+p.VAD, 0) {
		return nil, errors.New("bad model path")
	}
	return load(p.Runtime, p.VAD, 1, map[uintptr]string{recNemoCtcModel: p.Model, recTokens: p.Tokens})
}

// LoadModel loads the runtime (from runtimeDir) and a model of the catalogue other than the light one from its folder
// (m.Folder): a few seconds, and m.Memory. It has no voice detector (NewVAD fails).
func LoadModel(runtimeDir string, m Model, folder string) (*Engine, error) {
	if strings.ContainsRune(runtimeDir+folder, 0) {
		return nil, errors.New("bad model path")
	}
	f := func(i int) string { return filepath.Join(folder, m.Files[i]) }
	switch m.Kind {
	case KindNemoTransducer: // Parakeet TDT 0.6B v2
		return load(runtimeDir, "", m.threads, map[uintptr]string{recTransEncoder: f(0), recTransDecoder: f(1),
			recTransJoiner: f(2), recTokens: f(3), recModelType: "nemo_transducer"})
	case KindWhisper:
		e, err := load(runtimeDir, "", m.threads, map[uintptr]string{recWhisperEncoder: f(0), recWhisperDecoder: f(1),
			recTokens: f(2), recWhisperLanguage: "en", recWhisperTask: "transcribe"})
		if e != nil {
			e.longest, e.whisper, e.hindi = whisperLongest, true, m.Hindi
		}
		return e, err
	}
	return nil, fmt.Errorf("%s isn't loaded on its own", m.Name)
}

// load makes a recogniser with the given strings set (by offset), threads, and the settings all models share (Whisper
// takes its own number of mel bins from the model whatever feature_dim says).
func load(runtimeDir, vad string, threads int32, set map[uintptr]string) (*Engine, error) {
	if err := loadRuntime(runtimeDir); err != nil {
		return nil, err
	}
	var strs []*byte
	c := func(s string) *byte {
		b, err := cstr(s)
		if err != nil {
			b, _ = cstr("")
		}
		strs = append(strs, b)
		return b
	}
	var cfg [recSize / 8]uint64
	base := unsafe.Pointer(&cfg[0])
	*(*int32)(unsafe.Add(base, recSampleRate)) = Rate
	*(*int32)(unsafe.Add(base, recFeatureDim)) = 80
	for off, v := range set {
		*(**byte)(unsafe.Add(base, off)) = c(v)
	}
	*(*int32)(unsafe.Add(base, recNumThreads)) = threads
	*(**byte)(unsafe.Add(base, recProvider)) = c("cpu")
	*(**byte)(unsafe.Add(base, recDecoding)) = c("greedy_search")
	*(*int32)(unsafe.Add(base, recMaxActive)) = 4
	h := call("SherpaOnnxCreateOfflineRecognizer", uintptr(base))
	runtime.KeepAlive(strs)
	runtime.KeepAlive(&cfg)
	if h == 0 {
		return nil, errors.New("couldn't load the speech model")
	}
	return &Engine{rec: h, vad: vad}, nil
}

// Transcribe writes down the speech in samples (16 kHz mono, -1..1): about 25 ms for a second of speech with the
// light model. A clip longer than the model reads at once is read in equal pieces, joined.
func (e *Engine) Transcribe(samples []float32) (string, error) {
	return e.TranscribeLang(samples, LangEnglish)
}

// TranscribeLang is Transcribe in the languages lang (LangEnglish, LangHindiEnglish or whisperLanguage's codes). With LangHindiEnglish a model
// that can read Hindi (Model.Hindi) tells for each clip whether it is English or Hindi, and only those two: Whisper
// picks the language from the clip's start and writes it all in that one (Hindi in Devanagari, the English words in it
// as Whisper heard them, usually in Latin letters), never in a third. Any other model reads English as before.
func (e *Engine) TranscribeLang(samples []float32, lang string) (string, error) {
	if len(samples) == 0 {
		return "", nil
	}
	defer e.lock()()
	if e.rec == 0 {
		return "", errors.New("the speech model is closed")
	}
	if !e.hindi { // it reads only English
		lang = LangEnglish
	}
	if e.longest == 0 || len(samples) <= e.longest {
		return e.read(samples, lang, nil)
	}
	n := (len(samples) + e.longest - 1) / e.longest
	var parts []string
	for i := range n {
		t, err := e.read(samples[i*len(samples)/n:(i+1)*len(samples)/n], lang, nil)
		if err != nil {
			return "", err
		}
		if t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " "), nil
}

// SideBySide: readings from several goroutines run at the same time on this one loaded model, a Whisper's (sherpa-onnx
// decodes a stream of its own per reading, and ONNX Runtime runs one session from several threads; sherpa-onnx's own
// servers decode on one recogniser from a pool of threads), so readings after meetings may run at once without a
// second copy in memory (the server runs one at a time unless set: on a 24-thread PC two at once were slower in all,
// sidebyside_windows_test.go). Measured with Whisper large-v3: the same words as read one at a time. The others read
// one clip at a time, as before (the light model reads many times a second, a Parakeet on one thread).
func (e *Engine) SideBySide() bool { return e.whisper }

// lock holds e for a reading: shared when it reads side by side, else alone. It returns the unlock.
func (e *Engine) lock() func() {
	if e.SideBySide() {
		e.mu.RLock()
		return e.mu.RUnlock
	}
	e.mu.Lock()
	return e.mu.Unlock
}

// TranscribeWords is Transcribe with where each word starts (the light model; a Whisper gives no words). A clip
// longer than the model reads at once has no words either.
func (e *Engine) TranscribeWords(samples []float32) (string, []WordAt, error) {
	if len(samples) == 0 {
		return "", nil, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.rec == 0 {
		return "", nil, errors.New("the speech model is closed")
	}
	if e.longest > 0 && len(samples) > e.longest {
		t, err := e.read(samples, LangEnglish, nil)
		return t, nil, err
	}
	var words []WordAt
	t, err := e.read(samples, LangEnglish, &words)
	return t, words, err
}

// read reads one clip (e.lock held) in the languages lang (TranscribeLang; only English unless e.hindi); words, if set,
// gets the words and where each starts.
func (e *Engine) read(samples []float32, lang string, words *[]WordAt) (string, error) {
	st := call("SherpaOnnxCreateOfflineStream", e.rec)
	if st == 0 {
		return "", errors.New("the speech model failed")
	}
	defer call("SherpaOnnxDestroyOfflineStream", st)
	if e.whisper {
		tokens := whisperTokens
		if lang != LangEnglish {
			tokens = whisperTokensHindi
		}
		for _, o := range append([][2]string{{"max_tokens_per_second", tokens}}, whisperLanguage(lang)...) {
			key, _ := cstr(o[0])
			val, _ := cstr(o[1])
			call("SherpaOnnxOfflineStreamSetOption", st, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(val)))
			runtime.KeepAlive(key)
			runtime.KeepAlive(val)
		}
	}
	call("SherpaOnnxAcceptWaveformOffline", st, Rate, uintptr(unsafe.Pointer(&samples[0])), uintptr(len(samples)))
	runtime.KeepAlive(samples)
	call("SherpaOnnxDecodeOfflineStream", e.rec, st)
	res := call("SherpaOnnxGetOfflineStreamResult", st)
	if res == 0 {
		return "", errors.New("the speech model failed")
	}
	defer call("SherpaOnnxDestroyOfflineRecognizerResult", res)
	if words != nil && !e.whisper {
		*words = resultWords(res)
	}
	text := *(**byte)(at(res, 0)) // SherpaOnnxOfflineRecognizerResult.text
	if text == nil {
		return "", nil
	}
	return strings.TrimSpace(goString(text)), nil
}

// resultWords are a result's words and where each starts, from its pieces (SherpaOnnxOfflineRecognizerResult's
// timestamps at 8, count at 16, tokens_arr at 32; a piece that starts with a space starts a word).
func resultWords(res uintptr) []WordAt {
	n := int(*(*int32)(at(res, 16)))
	times, toks := *(*unsafe.Pointer)(at(res, 8)), *(*unsafe.Pointer)(at(res, 32))
	if n <= 0 || times == nil || toks == nil {
		return nil
	}
	var out []WordAt
	for i := range n {
		p := *(**byte)(unsafe.Add(toks, i*int(unsafe.Sizeof(uintptr(0)))))
		if p == nil {
			continue
		}
		tok := goString(p)
		sec := *(*float32)(unsafe.Add(times, i*4))
		if len(out) == 0 || strings.HasPrefix(tok, " ") {
			out = append(out, WordAt{At: int(sec * Rate)})
		}
		out[len(out)-1].Text += strings.TrimSpace(tok)
	}
	return out
}

// Close frees the model (after its detectors).
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.rec != 0 {
		call("SherpaOnnxDestroyOfflineRecognizer", e.rec)
		e.rec = 0
	}
}

// VAD is a voice detector (Silero VAD) for one audio stream. Not safe for concurrent use.
type VAD struct{ h uintptr }

// NewVAD starts a voice detector.
func (e *Engine) NewVAD() (*VAD, error) {
	if e.vad == "" {
		return nil, errors.New("this speech model has no voice detector")
	}
	model, err := cstr(e.vad)
	if err != nil {
		return nil, err
	}
	cpu, _ := cstr("cpu")
	var cfg vadConfig
	cfg.silero.model = model
	cfg.silero.threshold, cfg.silero.minSilence, cfg.silero.minSpeech = vadThreshold, vadMinSilence, vadMinSpeech
	cfg.silero.window, cfg.silero.maxSpeech = vadWindow, vadMaxSpeech
	cfg.sampleRate, cfg.numThreads, cfg.provider = Rate, 1, cpu
	h := createVAD(unsafe.Pointer(&cfg), vadBuffer)
	runtime.KeepAlive(&cfg)
	runtime.KeepAlive(model)
	runtime.KeepAlive(cpu)
	if h == 0 {
		return nil, errors.New("couldn't start the voice detector")
	}
	return &VAD{h: h}, nil
}

// Accept feeds audio.
func (v *VAD) Accept(samples []float32) {
	if v.h == 0 || len(samples) == 0 {
		return
	}
	call("SherpaOnnxVoiceActivityDetectorAcceptWaveform", v.h, uintptr(unsafe.Pointer(&samples[0])), uintptr(len(samples)))
	runtime.KeepAlive(samples)
	// the detector also keeps each finished stretch; Session keeps its own audio, so drop them
	for int32(call("SherpaOnnxVoiceActivityDetectorEmpty", v.h)) == 0 {
		call("SherpaOnnxVoiceActivityDetectorPop", v.h)
	}
}

// Speaking reports whether someone is speaking now.
func (v *VAD) Speaking() bool {
	return v.h != 0 && int32(call("SherpaOnnxVoiceActivityDetectorDetected", v.h)) != 0
}

// Reset starts over.
func (v *VAD) Reset() {
	if v.h != 0 {
		call("SherpaOnnxVoiceActivityDetectorReset", v.h)
	}
}

// Close frees the detector.
func (v *VAD) Close() {
	if v.h != 0 {
		call("SherpaOnnxDestroyVoiceActivityDetector", v.h)
		v.h = 0
	}
}

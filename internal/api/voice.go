package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	maxVoiceUploadBytes = 25 << 20 // 25 MiB
	maxTTSTextChars     = 8000
	voiceCmdTimeout     = 2 * time.Minute
)

var allowedWhisperModels = map[string]struct {
	filename string
	url      string
}{
	"base": {
		filename: "ggml-base.bin",
		url:      "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-base.bin",
	},
	"small": {
		filename: "ggml-small.bin",
		url:      "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.bin",
	},
	"large-v3-turbo": {
		filename: "ggml-large-v3-turbo.bin",
		url:      "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-large-v3-turbo.bin",
	},
}

var allowedVoiceLangs = map[string]bool{
	"auto": true,
	"id":   true,
	"en":   true,
}

type voiceDownloadState struct {
	mu       sync.Mutex
	active   bool
	model    string
	progress int
	errMsg   string
}

var allowedTTSModels = map[string]struct {
	filename string
	url      string
	jsonURL  string
}{
	"id_ID-news_tts-medium": {
		filename: "id_ID-news_tts-medium.onnx",
		url:      "https://huggingface.co/rhasspy/piper-voices/resolve/main/id/id_ID/news_tts/medium/id_ID-news_tts-medium.onnx",
		jsonURL:  "https://huggingface.co/rhasspy/piper-voices/resolve/main/id/id_ID/news_tts/medium/id_ID-news_tts-medium.onnx.json",
	},
	"en_US-lessac-medium": {
		filename: "en_US-lessac-medium.onnx",
		url:      "https://huggingface.co/rhasspy/piper-voices/resolve/main/en/en_US/lessac/medium/en_US-lessac-medium.onnx",
		jsonURL:  "https://huggingface.co/rhasspy/piper-voices/resolve/main/en/en_US/lessac/medium/en_US-lessac-medium.onnx.json",
	},
}

var (
	globalVoiceDownload voiceDownloadState
	globalTTSDownload   voiceDownloadState
)

type VoiceStatus struct {
	FFmpegInstalled  bool   `json:"ffmpeg_installed"`
	FFmpegPath       string `json:"ffmpeg_path,omitempty"`
	WhisperInstalled bool   `json:"whisper_installed"`
	WhisperPath      string `json:"whisper_path,omitempty"`
	ModelDir         string `json:"model_dir"`
	ModelPath        string `json:"model_path,omitempty"`
	ModelName        string `json:"model_name,omitempty"`
	ModelSizeBytes   int64  `json:"model_size_bytes,omitempty"`
	Ready            bool   `json:"ready"`
	Downloading      bool   `json:"downloading"`
	DownloadModel    string `json:"download_model,omitempty"`
	DownloadProgress int    `json:"download_progress"`
	DownloadError    string `json:"download_error,omitempty"`
}

func voiceModelDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".litecode", "whisper")
	}
	return filepath.Join(home, ".litecode", "whisper")
}

func findWhisperBinary() (string, bool) {
	for _, name := range []string{"whisper-cli", "whisper-cpp"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, true
		}
	}
	dir := voiceModelDir()
	names := []string{"whisper-cli", "whisper-cpp"}
	if runtime.GOOS == "windows" {
		names = []string{"whisper-cli.exe", "whisper-cpp.exe", "whisper-cli", "whisper-cpp"}
	}
	for _, name := range names {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, true
		}
	}
	return "", false
}

func findWhisperModel() (path, name string, size int64) {
	dirs := []string{voiceModelDir()}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, ".local", "share", "whisper"),
			filepath.Join(home, ".cache", "whisper"),
		)
	}
	// Prefer higher-accuracy models when multiple exist.
	preferred := []string{"ggml-large-v3-turbo.bin", "ggml-medium.bin", "ggml-small.bin", "ggml-base.bin", "ggml-tiny.bin"}
	for _, dir := range dirs {
		for _, fname := range preferred {
			p := filepath.Join(dir, fname)
			if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
				return p, fname, info.Size()
			}
		}
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".bin") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				return p, e.Name(), info.Size()
			}
		}
	}
	return "", "", 0
}

func currentVoiceStatus() VoiceStatus {
	ffmpegPath, ffmpegOK := exec.LookPath("ffmpeg")
	whisperPath, whisperOK := findWhisperBinary()
	modelPath, modelName, modelSize := findWhisperModel()

	globalVoiceDownload.mu.Lock()
	downloading := globalVoiceDownload.active
	dlModel := globalVoiceDownload.model
	dlProgress := globalVoiceDownload.progress
	dlErr := globalVoiceDownload.errMsg
	globalVoiceDownload.mu.Unlock()

	return VoiceStatus{
		FFmpegInstalled:  ffmpegOK == nil,
		FFmpegPath:       ffmpegPath,
		WhisperInstalled: whisperOK,
		WhisperPath:      whisperPath,
		ModelDir:         voiceModelDir(),
		ModelPath:        modelPath,
		ModelName:        modelName,
		ModelSizeBytes:   modelSize,
		Ready:            ffmpegOK == nil && whisperOK && modelPath != "",
		Downloading:      downloading,
		DownloadModel:    dlModel,
		DownloadProgress: dlProgress,
		DownloadError:    dlErr,
	}
}

func (s *Server) handleVoiceStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, currentVoiceStatus())
}

func (s *Server) handleVoiceDownloadModel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	model := strings.TrimSpace(req.Model)
	spec, ok := allowedWhisperModels[model]
	if !ok {
		writeError(w, http.StatusBadRequest, "unsupported model; choose base, small, or large-v3-turbo")
		return
	}

	globalVoiceDownload.mu.Lock()
	if globalVoiceDownload.active {
		globalVoiceDownload.mu.Unlock()
		writeError(w, http.StatusConflict, "model download already in progress")
		return
	}
	globalVoiceDownload.active = true
	globalVoiceDownload.model = model
	globalVoiceDownload.progress = 0
	globalVoiceDownload.errMsg = ""
	globalVoiceDownload.mu.Unlock()

	go func() {
		err := downloadWhisperModel(spec.url, filepath.Join(voiceModelDir(), spec.filename))
		globalVoiceDownload.mu.Lock()
		globalVoiceDownload.active = false
		if err != nil {
			globalVoiceDownload.errMsg = err.Error()
		} else {
			globalVoiceDownload.progress = 100
			globalVoiceDownload.errMsg = ""
		}
		globalVoiceDownload.mu.Unlock()
	}()

	writeJSON(w, http.StatusAccepted, currentVoiceStatus())
}

func downloadWhisperModel(url, dest string) error {
	return downloadFileWithProgress(url, dest, &globalVoiceDownload)
}

func downloadFileWithProgress(url, dest string, state *voiceDownloadState) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	client := &http.Client{Timeout: 30 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	part := dest + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}

	var written int64
	total := resp.ContentLength
	buf := make([]byte, 64*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := f.Write(buf[:n]); writeErr != nil {
				_ = f.Close()
				_ = os.Remove(part)
				return writeErr
			}
			written += int64(n)
			if total > 0 && state != nil {
				pct := int(written * 100 / total)
				state.mu.Lock()
				state.progress = pct
				state.mu.Unlock()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = f.Close()
			_ = os.Remove(part)
			return readErr
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(part)
		return err
	}
	return os.Rename(part, dest)
}

func (s *Server) handleVoiceTranscribe(w http.ResponseWriter, r *http.Request) {
	status := currentVoiceStatus()
	if !status.Ready {
		writeError(w, http.StatusBadRequest, "local whisper is not ready (requires ffmpeg, whisper-cli, and a model file)")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceUploadBytes)
	if err := r.ParseMultipartForm(maxVoiceUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "failed to read audio upload")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	lang := strings.TrimSpace(r.FormValue("lang"))
	if lang == "" {
		lang = "auto"
	}
	if !allowedVoiceLangs[lang] {
		writeError(w, http.StatusBadRequest, "unsupported language")
		return
	}

	file, _, err := r.FormFile("audio")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing audio file")
		return
	}
	defer file.Close()

	inFile, err := os.CreateTemp("", "litecode-voice-in-*.webm")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	inPath := inFile.Name()
	defer os.Remove(inPath)

	if _, err := io.Copy(inFile, file); err != nil {
		_ = inFile.Close()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := inFile.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	wavFile, err := os.CreateTemp("", "litecode-voice-out-*.wav")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	wavPath := wavFile.Name()
	_ = wavFile.Close()
	defer os.Remove(wavPath)

	ctx, cancel := context.WithTimeout(r.Context(), voiceCmdTimeout)
	defer cancel()

	ffCmd := exec.CommandContext(ctx, status.FFmpegPath, "-y", "-i", inPath, "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wavPath)
	if out, err := ffCmd.CombinedOutput(); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("audio conversion failed: %s", strings.TrimSpace(string(out))))
		return
	}

	wCmd := exec.CommandContext(ctx, status.WhisperPath, "-m", status.ModelPath, "-l", lang, "-nt", "-np", "-f", wavPath)
	out, err := wCmd.CombinedOutput()
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("whisper failed: %s", strings.TrimSpace(string(out))))
		return
	}

	text := strings.Join(strings.Fields(string(out)), " ")
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

type TTSStatus struct {
	PiperInstalled   bool   `json:"piper_installed"`
	PiperPath        string `json:"piper_path,omitempty"`
	ModelDir         string `json:"model_dir"`
	ModelPath        string `json:"model_path,omitempty"`
	ModelName        string `json:"model_name,omitempty"`
	ModelSizeBytes   int64  `json:"model_size_bytes,omitempty"`
	Ready            bool   `json:"ready"`
	Downloading      bool   `json:"downloading"`
	DownloadModel    string `json:"download_model,omitempty"`
	DownloadProgress int    `json:"download_progress"`
	DownloadError    string `json:"download_error,omitempty"`
}

func ttsModelDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".litecode", "piper")
	}
	return filepath.Join(home, ".litecode", "piper")
}

func findPiperBinary() (string, bool) {
	if p, err := exec.LookPath("piper"); err == nil {
		return p, true
	}
	dir := ttsModelDir()
	for _, name := range []string{"piper", "piper.exe"} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, true
		}
	}
	return "", false
}

func findTTSModel(preferLang string) (path, name string, size int64) {
	dirs := []string{ttsModelDir()}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "piper"))
	}
	var candidates []struct {
		path string
		name string
		size int64
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".onnx") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			info, err := e.Info()
			if err != nil || info.Size() == 0 {
				continue
			}
			if _, err := os.Stat(p + ".json"); err != nil {
				continue
			}
			candidates = append(candidates, struct {
				path string
				name string
				size int64
			}{path: p, name: e.Name(), size: info.Size()})
		}
	}
	if len(candidates) == 0 {
		return "", "", 0
	}
	prefix := ""
	switch preferLang {
	case "id":
		prefix = "id_ID"
	case "en":
		prefix = "en_US"
	}
	if prefix != "" {
		for _, c := range candidates {
			if strings.HasPrefix(c.name, prefix) {
				return c.path, c.name, c.size
			}
		}
	}
	return candidates[0].path, candidates[0].name, candidates[0].size
}

func currentTTSStatus(lang string) TTSStatus {
	piperPath, piperOK := findPiperBinary()
	modelPath, modelName, modelSize := findTTSModel(lang)

	globalTTSDownload.mu.Lock()
	downloading := globalTTSDownload.active
	dlModel := globalTTSDownload.model
	dlProgress := globalTTSDownload.progress
	dlErr := globalTTSDownload.errMsg
	globalTTSDownload.mu.Unlock()

	return TTSStatus{
		PiperInstalled:   piperOK,
		PiperPath:        piperPath,
		ModelDir:         ttsModelDir(),
		ModelPath:        modelPath,
		ModelName:        modelName,
		ModelSizeBytes:   modelSize,
		Ready:            piperOK && modelPath != "",
		Downloading:      downloading,
		DownloadModel:    dlModel,
		DownloadProgress: dlProgress,
		DownloadError:    dlErr,
	}
}

func (s *Server) handleTTSStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, currentTTSStatus(strings.TrimSpace(r.URL.Query().Get("lang"))))
}

func (s *Server) handleTTSDownloadModel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	model := strings.TrimSpace(req.Model)
	spec, ok := allowedTTSModels[model]
	if !ok {
		writeError(w, http.StatusBadRequest, "unsupported model; choose id_ID-news_tts-medium or en_US-lessac-medium")
		return
	}

	globalTTSDownload.mu.Lock()
	if globalTTSDownload.active {
		globalTTSDownload.mu.Unlock()
		writeError(w, http.StatusConflict, "voice model download already in progress")
		return
	}
	globalTTSDownload.active = true
	globalTTSDownload.model = model
	globalTTSDownload.progress = 0
	globalTTSDownload.errMsg = ""
	globalTTSDownload.mu.Unlock()

	go func() {
		dest := filepath.Join(ttsModelDir(), spec.filename)
		err := downloadFileWithProgress(spec.jsonURL, dest+".json", nil)
		if err == nil {
			err = downloadFileWithProgress(spec.url, dest, &globalTTSDownload)
		}
		globalTTSDownload.mu.Lock()
		globalTTSDownload.active = false
		if err != nil {
			globalTTSDownload.errMsg = err.Error()
		} else {
			globalTTSDownload.progress = 100
			globalTTSDownload.errMsg = ""
		}
		globalTTSDownload.mu.Unlock()
	}()

	writeJSON(w, http.StatusAccepted, currentTTSStatus(""))
}

func (s *Server) handleTTSSpeak(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string  `json:"text"`
		Lang string  `json:"lang"`
		Rate float64 `json:"rate"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	if len([]rune(text)) > maxTTSTextChars {
		runes := []rune(text)
		text = string(runes[:maxTTSTextChars])
	}
	lang := strings.TrimSpace(req.Lang)
	if lang == "" {
		lang = "auto"
	}
	if !allowedVoiceLangs[lang] {
		writeError(w, http.StatusBadRequest, "unsupported language")
		return
	}
	status := currentTTSStatus(lang)
	if !status.Ready {
		writeError(w, http.StatusBadRequest, "local piper TTS is not ready (requires piper binary and an .onnx voice model)")
		return
	}

	rate := req.Rate
	if rate < 0.5 || rate > 2.0 {
		rate = 1.0
	}
	lengthScale := 1.0 / rate

	wavFile, err := os.CreateTemp("", "litecode-tts-*.wav")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	wavPath := wavFile.Name()
	_ = wavFile.Close()
	defer os.Remove(wavPath)

	ctx, cancel := context.WithTimeout(r.Context(), voiceCmdTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, status.PiperPath,
		"--model", status.ModelPath,
		"--length_scale", fmt.Sprintf("%.2f", lengthScale),
		"--output_file", wavPath,
	)
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("piper failed: %s", strings.TrimSpace(string(out))))
		return
	}

	audioBytes, err := os.ReadFile(wavPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(audioBytes)
}

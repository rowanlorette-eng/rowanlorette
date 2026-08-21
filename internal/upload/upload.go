package upload

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"umbrella/internal/config"
	"umbrella/internal/storage/sqlite"

	"github.com/google/uuid"
)

// ===== КАЧЕСТВА =====

var VIDEOPATH = config.CFG.VideosPath
var STATICPATH = config.CFG.StaticPath
var MODE = config.CFG.FFmpegProfile
var FFMPATH = config.CFG.FFmpegPATH

func init() {
	mime.AddExtensionType(".m3u8", "application/vnd.apple.mpegurl")
	mime.AddExtensionType(".mp4", "video/mp4")
	mime.AddExtensionType(".m4s", "video/iso.segment")
	mime.AddExtensionType(".ts", "video/mp2t")
}

type Quality struct {
	ID     string // "1080"
	Label  string // "1080p"
	Height int    // 1080
}

var AllQualities = []Quality{
	{"4320", "4320p", 4320},
	{"2160", "2160p", 2160},
	{"1440", "1440p", 1440},
	{"1080", "1080p", 1080},
	{"720", "720p", 720},
	{"480", "480p", 480},
	{"360", "360p", 360},
	{"240", "240p", 240},
	{"144", "144p", 144},
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{
		"error": msg,
	})
}

// ===== API ОТВЕТ =====

type StageDTO struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type VideoAPIResponse struct {
	Stages       []StageDTO `json:"stages"`
	CurrentStage string     `json:"current_stage"`
	Status       string     `json:"status"`
	Progress     int        `json:"progress"`
}
type ffprobeOutput struct {
	Format struct {
		Tags map[string]string `json:"tags"`
	} `json:"format"`
}

var ffmpegVideoArgs = map[string][]string{
	// === CPU ===
	"cpu": {
		"-c:v", "libx264",
		"-preset", "slow",
		"-crf", "18",
		"-maxrate", "20M",
		"-bufsize", "40M",
		"-pix_fmt", "yuv420p",
	},

	// === Intel QSV ===
	"intel": {
		"-c:v", "h264_qsv",
	},

	// === NVIDIA NVENC ===
	"nvidia": {
		"-c:v", "h264_nvenc",
		"-preset", "p5",
		"-rc", "vbr",
		"-cq", "19",
		"-b:v", "0",
		"-maxrate", "25M",
		"-bufsize", "50M",
		"-pix_fmt", "yuv420p",
	},

	// === NVIDIA HEVC ===
	"h265_nvenc": {
		"-c:v", "hevc_nvenc",
		"-preset", "p4",
		"-tune", "hq",
		"-pix_fmt", "yuv420p",
	},

	// === AMD VAAPI ===
	"amd_vaapi": {
		"-c:v", "h264_vaapi",
	},

	// === AMD AMF ===
	"amd_amf": {
		"-c:v", "h264_amf",
	},
}

func hasAudioStream(input string) (bool, error) {
	cmd := exec.Command(
		"ffprobe",
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=index",
		"-of", "csv=p=0",
		input,
	)

	out, err := cmd.Output()
	if err != nil {
		return false, err
	}

	return strings.TrimSpace(string(out)) != "", nil
}

func selectQualitiesByHeight(h int, all bool) []Quality {
	if h <= 0 {
		return nil
	}

	// собираем доступные (<= исходного)
	var available []Quality
	for _, q := range AllQualities {
		if q.Height <= h {
			available = append(available, q)
		}
	}

	if len(available) == 0 {
		return []Quality{
			{
				ID:     strconv.Itoa(h),
				Label:  fmt.Sprintf("%dp", h),
				Height: h,
			},
		}
	}

	// === РЕЖИМ 1: полный ladder ===
	if all {
		return available
	}

	// === РЕЖИМ 2: экономный ===
	// max + 1080 (если есть)

	max := available[0] // у тебя список уже отсортирован сверху вниз

	result := []Quality{max}

	// если максимум уже 1080 или ниже — больше ничего не нужно
	if max.Height <= 1080 {
		return result
	}

	// ищем 1080
	for _, q := range available {
		if q.Height == 1080 {
			result = append(result, q)
			break
		}
	}

	return result
}

func getVideoResolution(input string) (width int, height int, err error) {
	cmd := exec.Command(
		"ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height",
		"-of", "csv=s=x:p=0", // s=x задает разделитель 'x'
		input,
	)

	out, err := cmd.Output()
	if err != nil {
		return 0, 0, err
	}

	// 1. Убираем пробелы и переносы строк
	cleanOut := strings.TrimSpace(string(out))

	// 2. Если в конце затесался 'x', убираем его
	cleanOut = strings.TrimSuffix(cleanOut, "x")

	// 3. Разбиваем строку
	parts := strings.Split(cleanOut, "x")

	// Логируем для отладки, что именно мы получили
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("invalid resolution output: '%s'", cleanOut)
	}

	w, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid width '%s': %v", parts[0], err)
	}

	h, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid height '%s': %v", parts[1], err)
	}

	log.Printf("VIDEO RESOLUTION: %d x %d", w, h)

	return w, h, nil
}

func GetVideoDescription(path string) (string, error) {
	cmd := exec.Command(
		"ffprobe",
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		path,
	)

	out, err := cmd.Output()
	if err != nil {
		return "", err
	}

	var data ffprobeOutput
	if err := json.Unmarshal(out, &data); err != nil {
		return "", err
	}

	tags := data.Format.Tags

	// популярные варианты хранения описания
	if v, ok := tags["description"]; ok {
		return v, nil
	}
	if v, ok := tags["comment"]; ok {
		return v, nil
	}
	if v, ok := tags["synopsis"]; ok {
		return v, nil
	}

	return "", nil
}

func UploadStartHandler(storage *sqlite.Storage) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		id := uuid.New().String()

		dir := filepath.Join(VIDEOPATH, id, "chunks")

		if err := os.MkdirAll(dir, 0755); err != nil {
			http.Error(w, "cannot create upload dir", http.StatusInternalServerError)
			return
		}

		err := storage.CreateVideo(id, "", "uploading", 0)
		if err != nil {
			http.Error(w, "cannot create video record", http.StatusInternalServerError)
			return
		}

		resp := map[string]string{
			"id": id,
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}
}

func UploadChunkHandler() http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		err := r.ParseMultipartForm(32 << 20)
		if err != nil {
			http.Error(w, "multipart parse error", 400)
			return
		}

		id := r.FormValue("id")
		indexStr := r.FormValue("index")

		if id == "" || indexStr == "" {
			http.Error(w, "missing params", 400)
			return
		}

		index, err := strconv.Atoi(indexStr)
		if err != nil || index < 0 {
			http.Error(w, "invalid chunk index", 400)
			return
		}

		file, _, err := r.FormFile("chunk")
		if err != nil {
			http.Error(w, "chunk missing", 400)
			return
		}
		defer file.Close()

		dir := filepath.Join(VIDEOPATH, id, "chunks")

		if err := os.MkdirAll(dir, 0755); err != nil {
			http.Error(w, "cannot create dir", 500)
			return
		}

		partPath := filepath.Join(dir, fmt.Sprintf("%d.part", index))

		// если chunk уже существует — пропускаем
		if _, err := os.Stat(partPath); err == nil {
			w.Write([]byte("ok"))
			return
		}

		out, err := os.Create(partPath)
		if err != nil {
			http.Error(w, "cannot create chunk", 500)
			return
		}
		defer out.Close()

		_, err = io.Copy(out, file)
		if err != nil {
			http.Error(w, "cannot save chunk", 500)
			return
		}

		w.Write([]byte("ok"))
	}
}

func PublishHandler(storage *sqlite.Storage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		id := r.FormValue("id")
		title := r.FormValue("title")
		thumbTime := r.FormValue("thumb_time")
		allQualities := r.FormValue("all_qualities") == "1"

		if id == "" || title == "" || thumbTime == "" {
			writeJSONError(w, http.StatusBadRequest, "missing parameters")
			return
		}

		dir := filepath.Join(VIDEOPATH, id)

		input, err := filepath.Abs(filepath.Join(dir, "input.mp4"))
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "cannot resolve input path")
			return
		}

		if _, err := os.Stat(input); err != nil {
			writeJSONError(w, http.StatusBadRequest, "input video not found")
			return
		}

		// обновляем статус
		if err := storage.SetVideoProcessing(id, title); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}

		// запускаем pipeline
		// сохраняем в БД
		if err := storage.SetVideoAllQualities(id, allQualities); err != nil {
			log.Println("SetVideoAllQualities error:", err)
		}

		go func() {
			err := Transcode(storage, id, input, dir, thumbTime, allQualities)
			if err != nil {
				log.Println("TRANSCODE ERROR:", err)
				storage.SetVideoError(id)
			}
		}()

		w.Write([]byte("ok"))
	}
}

func UploadFinishHandler(storage *sqlite.Storage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req struct {
			ID          string `json:"id"`
			Filename    string `json:"filename"`
			TotalChunks int    `json:"total_chunks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", 400)
			return
		}

		if req.TotalChunks <= 0 {
			http.Error(w, "invalid chunk count", 400)
			return
		}

		dir := filepath.Join(VIDEOPATH, req.ID)
		chunks := filepath.Join(dir, "chunks")
		input := filepath.Join(dir, "input.mp4")
		tmp := filepath.Join(dir, "input.tmp")

		// --- собираем чанки ---
		out, err := os.Create(tmp)
		if err != nil {
			http.Error(w, "cannot create tmp file", 500)
			return
		}
		buf := make([]byte, 1024*1024)
		for i := 0; i < req.TotalChunks; i++ {
			part := filepath.Join(chunks, fmt.Sprintf("%d.part", i))
			if _, err := os.Stat(part); err != nil {
				out.Close()
				os.Remove(tmp)
				http.Error(w, "missing chunk "+strconv.Itoa(i), 400)
				return
			}
			in, err := os.Open(part)
			if err != nil {
				out.Close()
				os.Remove(tmp)
				http.Error(w, "cannot open chunk", 500)
				return
			}
			io.CopyBuffer(out, in, buf)
			in.Close()
		}
		out.Close()

		// --- перемещаем в input ---
		if err := os.Rename(tmp, input); err != nil {
			os.Remove(tmp)
			http.Error(w, "finalize failed", 500)
			return
		}
		os.RemoveAll(chunks)

		width, height, err := getVideoResolution(input)
		if err != nil {
			log.Println("ffprobe resolution error:", err)
			height = 1080
			width = 1920
		}

		if err := storage.SetVideoMeta(req.ID, width, height); err != nil {
			log.Println("SetVideoMeta error:", err)
		}

		// --- сохраняем запись в БД ---
		if err := storage.SetVideoUploaded(req.ID, req.Filename); err != nil {
			http.Error(w, "db error", 500)
			return
		}

		// --- проверяем, аудио или видео ---
		ext := strings.ToLower(filepath.Ext(req.Filename))
		isAudio := ext == ".mp3" || ext == ".wav" || ext == ".flac"

		if isAudio {
			tmpVideo := filepath.Join(dir, "tmp_input.mp4")
			// Целевой путь, где фронтенд ожидает увидеть обложку
			finalCoverPath := filepath.Join(dir, "thumb.jpg")

			// --- пытаемся извлечь обложку из аудио ---
			extractCmd := exec.Command(FFMPATH, "-y", "-i", input, "-an", "-vcodec", "copy", finalCoverPath)

			// Выполняем команду и проверяем, создался ли файл
			if err := extractCmd.Run(); err != nil || !fileExists(finalCoverPath) {
				if err != nil {
					log.Println("FFmpeg extract error:", err)
				}

				// Если извлечение не удалось, берем дефолтную обложку
				defaultSource := getDefaultCover()
				log.Println("Using default cover from:", defaultSource)

				if !fileExists(defaultSource) {
					log.Println("Critical: default cover missing at", defaultSource)
					storage.SetVideoError(req.ID)
					http.Error(w, "default cover missing", 500)
					return
				}

				// КОПИРУЕМ дефолтный файл в папку с видео под именем thumb.jpg
				if err := copyFile(defaultSource, finalCoverPath); err != nil {
					log.Println("Error copying default cover:", err)
					storage.SetVideoError(req.ID)
					http.Error(w, "failed to copy cover", 500)
					return
				}
			}

			// --- длительность аудио ---
			duration, err := getAudioDuration(input)
			if err != nil {
				duration = 5
			}

			log.Println("Using cover:", finalCoverPath)

			// Определяем целевое разрешение (можно вынести в константы)
			targetW := "1024"
			targetH := "576"

			filterChain := fmt.Sprintf(
				"scale=%s:%s:force_original_aspect_ratio=decrease,pad=%s:%s:(ow-iw)/2:(oh-ih)/2,format=yuv420p",
				targetW, targetH, targetW, targetH,
			)

			// --- создаём видео с одним кадром ---
			cmd := exec.Command(FFMPATH,
				"-y",
				"-loop", "1",
				"-i", finalCoverPath,
				"-i", input,
				"-vf", filterChain,
				"-c:v", "libx264",
				"-preset", "veryfast", // ускоряет создание для одного кадра
				"-t", fmt.Sprintf("%.2f", duration),
				"-c:a", "copy",
				"-map_metadata", "1",
				"-shortest", // гарантирует завершение по самому короткому потоку
				tmpVideo,
			)

			out, err := cmd.CombinedOutput()
			if err != nil {
				log.Println("audio→video failed:", string(out), err)
				storage.SetVideoError(req.ID)
				http.Error(w, "audio→video failed", 500)
				return
			}

			// --- заменяем оригинальный input.mp4 ---
			os.Remove(input)
			if err := os.Rename(tmpVideo, input); err != nil {
				log.Println("rename tmp_input.mp4 failed:", err)
				storage.SetVideoError(req.ID)
				http.Error(w, "rename failed", 500)
				return
			}

		} else {

		}

		// --- обновляем описание асинхронно ---
		go func() {
			// --- извлекаем description из исходного аудио ---
			desc, err := GetVideoDescription(input)
			if err != nil {
				log.Println("metadata read error for audio:", err)
			} else if desc != "" {
				if err := storage.SetVideoDescription(req.ID, desc); err != nil {
					log.Println("cannot save description for audio:", err)
				}
			}
		}()

		w.Write([]byte("ok"))
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func VideoStatusHandler(storage *sqlite.Storage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {

		id := strings.TrimPrefix(r.URL.Path, "/api/video-status/")
		id = strings.TrimSpace(id)

		if id == "" {
			writeJSONError(w, http.StatusBadRequest, "missing id")
			return
		}

		v, err := storage.GetVideo(id)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if v == nil {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}

		// =========================
		// ВАЖНО: БЕЗ ffprobe в status
		// =========================
		// fallback значение (если файл ещё не готов или метаданные не известны)
		// если видео уже готово — можно попытаться аккуратно определить размер,
		// но ТОЛЬКО если input существует
		// --- фикс: учитываем текущую стадию ---
		maxHeight := v.Height

		// если уже есть текущая стадия (например "1440")
		if v.Stage != "" {
			if h, err := strconv.Atoi(v.Stage); err == nil {
				if h > maxHeight {
					maxHeight = h
				}
			}
		}
		if maxHeight <= 0 {
			resp := VideoAPIResponse{
				Stages:       []StageDTO{},
				CurrentStage: "",
				Status:       v.Status,
				Progress:     v.Progress,
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		// генерируем стадии
		all := v.AllQualities

		qualities := selectQualitiesByHeight(maxHeight, all)

		stages := make([]StageDTO, 0, len(qualities))
		for _, q := range qualities {
			stages = append(stages, StageDTO{
				ID:    q.ID,
				Label: q.Label,
			})
		}

		current := v.Stage
		if current == "" && len(qualities) > 0 {
			current = qualities[0].ID
		}

		resp := VideoAPIResponse{
			Stages:       stages,
			CurrentStage: current,
			Status:       v.Status,
			Progress:     v.Progress,
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}
}

func Transcode(storage *sqlite.Storage, id string, input string, dir string, thumbTime string, all bool) error {

	// ============================================
	// 1. Делаем все рабочие пути абсолютными
	// ============================================

	absInput, err := filepath.Abs(input)
	if err != nil {
		storage.SetVideoError(id)
		return fmt.Errorf("cannot resolve input path: %w", err)
	}

	input = absInput

	absDir, err := filepath.Abs(dir)
	if err != nil {
		storage.SetVideoError(id)
		return fmt.Errorf("cannot resolve video directory: %w", err)
	}

	dir = absDir

	// ============================================
	// 2. Проверяем input
	// ============================================

	if !fileExists(input) {
		storage.SetVideoError(id)
		return fmt.Errorf("input file not found: %s", input)
	}

	log.Println("INPUT:", input)
	log.Println("VIDEO DIR:", dir)

	// ============================================
	// 3. Получаем длительность
	// ============================================

	duration, err := getVideoDuration(input)
	if err != nil {
		storage.SetVideoError(id)
		return fmt.Errorf("failed to get video duration: %w", err)
	}

	// Нормализуем thumbnail time.
	if t, err := strconv.ParseFloat(thumbTime, 64); err == nil {

		if t < 0 {
			t = 0
		}

		if duration > 1 && t > duration-1 {
			t = duration - 1
		}

		thumbTime = fmt.Sprintf("%.2f", t)
	}

	// ============================================
	// 3. Получаем разрешение
	// ============================================

	width, height, err := getVideoResolution(input)
	if err != nil {
		storage.SetVideoError(id)
		return fmt.Errorf("ffprobe resolution failed: %w", err)
	}

	if width <= 0 || height <= 0 {
		storage.SetVideoError(id)
		return fmt.Errorf(
			"invalid video resolution: %dx%d",
			width,
			height,
		)
	}

	log.Printf(
		"VIDEO: %d x %d",
		width,
		height,
	)

	// ============================================
	// 4. Проверяем наличие аудио
	// ============================================

	hasAudio, err := hasAudioStream(input)
	if err != nil {
		storage.SetVideoError(id)
		return fmt.Errorf(
			"ffprobe audio detection failed: %w",
			err,
		)
	}

	log.Printf(
		"HAS AUDIO: %v",
		hasAudio,
	)

	if !hasAudio {
		storage.SetVideoError(id)
		return fmt.Errorf(
			"input video has no audio stream; separate audio HLS cannot be created",
		)
	}

	// ============================================
	// 5. Выбираем encoder profile
	// ============================================

	profile, ok := ffmpegVideoArgs[MODE]

	if !ok {
		log.Println(
			"Unknown MODE, fallback to cpu:",
			MODE,
		)

		profile = ffmpegVideoArgs["cpu"]
	}

	log.Println(
		"PROFILE:",
		profile,
	)

	// ============================================
	// 6. Выбираем качества
	// ============================================

	qualities := selectQualitiesByHeight(
		height,
		all,
	)

	if len(qualities) == 0 {
		storage.SetVideoError(id)
		return fmt.Errorf(
			"no qualities generated",
		)
	}

	// ============================================
	// 7. Создаём AAC ОДИН РАЗ
	// ============================================

	audioPath := filepath.Join(
		dir,
		"audio.m4a",
	)

	audioPath, err = filepath.Abs(audioPath)
	if err != nil {
		return err
	}

	audioArgs := []string{
		"-y",

		"-i", input,

		"-vn",

		"-map", "0:a:0",

		"-c:a", "aac",
		"-b:a", "256k",
		"-ar", "44100",
		"-ac", "2",

		audioPath,
	}

	log.Println(
		"AUDIO ARGS:",
		strings.Join(
			audioArgs,
			" ",
		),
	)

	if err := runFFmpeg(
		audioArgs,
		"",
	); err != nil {

		storage.SetVideoError(id)

		return fmt.Errorf(
			"audio encoding failed: %w",
			err,
		)
	}

	// ============================================
	// 8. Создаём ОДИН AUDIO HLS
	// ============================================

	audioDir := filepath.Join(
		dir,
		"audio",
	)

	if err := os.MkdirAll(
		audioDir,
		0755,
	); err != nil {

		storage.SetVideoError(id)

		return fmt.Errorf(
			"cannot create audio directory: %w",
			err,
		)
	}

	audioHLSArgs := []string{
		"-y",

		"-i", audioPath,

		"-map", "0:a:0",

		// AAC уже был закодирован.
		"-c:a", "copy",

		// Единая длина сегментов.
		"-hls_time", "4",

		"-hls_playlist_type", "vod",

		"-hls_segment_type", "fmp4",

		"-hls_fmp4_init_filename",
		"init.mp4",

		"-hls_segment_filename",
		"seg%03d.m4s",

		"index.m3u8",
	}

	log.Println(
		"AUDIO HLS ARGS:",
		strings.Join(
			audioHLSArgs,
			" ",
		),
	)

	if err := runFFmpeg(
		audioHLSArgs,
		audioDir,
	); err != nil {

		storage.SetVideoError(id)

		return fmt.Errorf(
			"audio HLS failed: %w",
			err,
		)
	}

	// Больше не нужен.
	if err := os.Remove(audioPath); err != nil {
		log.Println(
			"cannot remove temporary audio.m4a:",
			err,
		)
	}

	// ============================================
	// 9. VIDEO QUALITY → HLS
	//
	// БЕЗ temp MP4
	// ============================================

	for i, q := range qualities {

		progress := 10 + int(
			float64(i+1)/
				float64(len(qualities))*
				80,
		)

		if err := storage.SetVideoStage(
			id,
			q.ID,
			progress,
		); err != nil {
			log.Println(
				"SetVideoStage error:",
				err,
			)
		}

		outDir := filepath.Join(
			dir,
			q.ID,
		)

		if err := os.MkdirAll(
			outDir,
			0755,
		); err != nil {
			storage.SetVideoError(id)
			return err
		}

		hlsArgs := []string{
			"-y",

			// =====================================
			// INPUT
			// =====================================

			"-i", input,

			// =====================================
			// Только video
			// =====================================

			"-map", "0:v:0",

			// =====================================
			// Scale
			// =====================================

			"-vf",
			fmt.Sprintf(
				"scale=-2:%d",
				q.Height,
			),

			// =====================================
			// VIDEO ENCODER
			// =====================================

		}

		hlsArgs = append(
			hlsArgs,
			profile...,
		)

		// =========================================
		// Синхронизация keyframes
		//
		// HLS = 4 sec
		// Keyframe = каждые 4 sec
		//
		// Это помогает делать adaptive switching
		// между 1440/1080/720 более предсказуемым.
		// =========================================

		hlsArgs = append(
			hlsArgs,

			"-force_key_frames",
			"expr:gte(t,n_forced*4)",

			// =====================================
			// Audio НЕТ
			// =====================================

			"-an",

			// =====================================
			// fMP4
			// =====================================

			"-movflags",
			"+empty_moov+default_base_moof+frag_keyframe",

			// =====================================
			// HLS
			// =====================================

			"-hls_time", "4",

			"-hls_playlist_type", "vod",

			"-hls_segment_type", "fmp4",

			"-hls_fmp4_init_filename",
			"init.mp4",

			"-hls_segment_filename",
			"seg%03d.m4s",

			"index.m3u8",
		)

		log.Println(
			"VIDEO HLS ARGS:",
			strings.Join(
				hlsArgs,
				" ",
			),
		)

		if err := runFFmpeg(
			hlsArgs,
			outDir,
		); err != nil {

			storage.SetVideoError(id)

			return fmt.Errorf(
				"HLS conversion failed for quality %s: %w",
				q.ID,
				err,
			)
		}
	}

	// ============================================
	// 10. MASTER PLAYLIST
	// ============================================

	masterPath := filepath.Join(
		dir,
		"master.m3u8",
	)

	f, err := os.Create(masterPath)
	if err != nil {
		storage.SetVideoError(id)
		return err
	}
	defer f.Close()

	if _, err := f.WriteString(
		"#EXTM3U\n",
	); err != nil {
		return err
	}

	if _, err := f.WriteString(
		"#EXT-X-VERSION:7\n",
	); err != nil {
		return err
	}

	// ============================================
	// AUDIO GROUP
	// ============================================

	audioMedia := `#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio",NAME="AAC",DEFAULT=YES,AUTOSELECT=YES,URI="audio/index.m3u8"` + "\n"

	if _, err := f.WriteString(
		audioMedia,
	); err != nil {
		return err
	}

	// ============================================
	// VIDEO VARIANTS
	// ============================================

	aspect := float64(width) /
		float64(height)

	// Нормальный bitrate ladder.
	//
	// Это примерные значения.
	// Позже можно настроить под свой CDN/storage.
	bitrateByHeight := map[int]int{
		4320: 25000000,
		2160: 16000000,
		1440: 10000000,
		1080: 6000000,
		720:  3500000,
		480:  1800000,
		360:  1000000,
		240:  500000,
		144:  250000,
	}

	for _, q := range qualities {

		videoWidth := int(
			float64(q.Height) * aspect,
		)

		if videoWidth%2 != 0 {
			videoWidth--
		}

		bandwidth, ok := bitrateByHeight[q.Height]
		if !ok {
			bandwidth = 1000000
		}

		line := fmt.Sprintf(
			"#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d,AUDIO=\"audio\"\n%s/index.m3u8\n",
			bandwidth,
			videoWidth,
			q.Height,
			q.ID,
		)

		if _, err := f.WriteString(
			line,
		); err != nil {
			return err
		}
	}

	// ============================================
	// 11. THUMBNAIL
	// ============================================

	thumbPath := filepath.Join(
		dir,
		"thumb.jpg",
	)

	cmd := exec.Command(
		FFMPATH,

		"-y",

		"-ss",
		thumbTime,

		"-i",
		input,

		"-frames:v",
		"1",

		"-q:v",
		"2",

		thumbPath,
	)

	if out, err := cmd.CombinedOutput(); err != nil {

		log.Println(
			"thumbnail error:",
			string(out),
		)

		storage.SetVideoError(id)

		return fmt.Errorf(
			"thumbnail failed: %w",
			err,
		)
	}

	// ============================================
	// 12. Финальный stage
	// ============================================

	last := qualities[len(qualities)-1].ID

	if err := storage.SetVideoStage(
		id,
		last,
		100,
	); err != nil {
		log.Println(
			"SetVideoStage final error:",
			err,
		)
	}

	// ============================================
	// 13. HLS FORMAT
	// ============================================

	if err := storage.SetVideoHLSFormat(
		id,
		"fmp4",
	); err != nil {

		log.Println(
			"SetVideoHLSFormat error:",
			err,
		)
	}

	// ============================================
	// 14. READY
	// ============================================

	if err := storage.SetVideoReadyWithThumbnail(
		id,
		"/api/stream/"+id+"/thumb.jpg",
	); err != nil {
		return err
	}

	// ============================================
	// 15. INPUT больше не нужен
	// ============================================

	if err := os.Remove(input); err != nil {
		log.Println(
			"cannot remove input:",
			err,
		)
	}

	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func getDefaultCover() string {
	return filepath.Join(STATICPATH, "def.jpg")
}

func runFFmpeg(args []string, dir string) error {
	cmd := exec.Command(
		FFMPATH,
		args...,
	)

	if dir != "" {
		cmd.Dir = dir
	}

	out, err := cmd.CombinedOutput()

	if err != nil {
		log.Println("FFMPEG FAILED")
		log.Println("DIR:", dir)
		log.Println(
			"ARGS:",
			strings.Join(args, " "),
		)
		log.Println(
			"OUTPUT:",
			string(out),
		)

		return fmt.Errorf(
			"ffmpeg error: %w",
			err,
		)
	}

	// ============================================
	// Проверяем последний аргумент как output.
	// Для HLS это index.m3u8.
	// ============================================

	if len(args) == 0 {
		return nil
	}

	lastArg := args[len(args)-1]

	if strings.HasPrefix(lastArg, "-") {
		return nil
	}

	outputPath := lastArg

	if dir != "" &&
		!filepath.IsAbs(outputPath) {

		outputPath = filepath.Join(
			dir,
			outputPath,
		)
	}

	if _, err := os.Stat(outputPath); err != nil {

		log.Println("FFMPEG FAILED: output file not created")

		log.Println("EXPECTED OUTPUT:", outputPath)

		log.Println("OUTPUT:", string(out))

		return fmt.Errorf("output file not created: %s", outputPath)
	}

	return nil
}

func getAudioDuration(path string) (float64, error) {
	cmd := exec.Command(
		"ffprobe",
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
}

func getVideoDuration(input string) (float64, error) {
	cmd := exec.Command(
		"ffprobe",
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		input,
	)

	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}

	return strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
}

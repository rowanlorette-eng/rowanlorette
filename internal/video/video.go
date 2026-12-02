package video

import (
	"encoding/json"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"umbrella/internal/config"
	"umbrella/internal/storage/sqlite"
)

var VIDEOPATH = config.CFG.VideosPath

func init() {
	mime.AddExtensionType(".m3u8", "application/vnd.apple.mpegurl")
	mime.AddExtensionType(".ts", "video/mp2t")
	mime.AddExtensionType(".m4s", "video/iso.segment")
	mime.AddExtensionType(".mp4", "video/mp4")
}

type VideoResponse struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	StreamURL   string `json:"stream_url"`
	Thumbnail   string `json:"thumbnail"`
	Description string `json:"description"`
	Progress    int    `json:"progress"`
	Stage       string `json:"stage"`
}

func ListVideos(storage *sqlite.Storage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		offset := 0
		limit := 10

		if o := r.URL.Query().Get("offset"); o != "" {
			if v, err := strconv.Atoi(o); err == nil {
				offset = v
			}
		}
		if l := r.URL.Query().Get("limit"); l != "" {
			if v, err := strconv.Atoi(l); err == nil {
				limit = v
			}
		}

		if limit > 50 {
			limit = 50
		}

		videos, err := storage.ListVideos(limit, offset)
		if err != nil {
			http.Error(w, fmt.Sprintf("failed to load videos: %v", err), http.StatusInternalServerError)
			return
		}

		// Преобразуем в VideoResponse
		var resp []VideoResponse
		for _, v := range videos {
			resp = append(resp, VideoResponse{
				ID:        v.ID,
				Title:     v.Title,
				Status:    v.Status,
				Progress:  v.Progress,
				Thumbnail: v.Thumbnail,
				StreamURL: "/api/stream/" + v.ID + "/master.m3u8",
			})
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}
}

// RandomVideoHandler returns an HTTP handler that responds with a random video ID from the storage.
// It queries the storage for a random video ID and writes it as a plain text response.
// If an error occurs while retrieving the ID, it returns a 500 Internal Server Error.
// If no videos are available, it returns a 404 Not Found.
func RandomVideoHandler(storage *sqlite.Storage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := storage.GetRandomVideoID()
		if err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		if id == "" {
			http.Error(w, "no videos available", http.StatusNotFound)
			return
		}

		w.Write([]byte(id))
	}
}

// writeJSONError writes an HTTP error response in JSON format with the given status code and error message.
// It sets the Content-Type header to application/json and encodes the error as a JSON object.
// Вспомогательная функция для JSON ошибок
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{
		"error": msg,
	})
}

// GetVideoHandler returns an HTTP handler that retrieves and returns video details by ID.
// It extracts the video ID from the URL path (/api/video/{id}), validates it, and fetches
// the video from the storage.
//
// The handler performs the following steps:
//  1. Extracts and trims the video ID from the URL path.
//  2. If the ID is empty, returns HTTP 400 (Bad Request) with a JSON error.
//  3. Fetches the video from storage using storage.GetVideo().
//  4. If a database error occurs, returns HTTP 500 (Internal Server Error).
//  5. If the video is not found, returns HTTP 404 (Not Found) with a JSON error.
//  6. Normalizes the video stage field based on its status:
//     - "processing" → "init"
//     - "ready" → "done"
//     - "error" → "error"
//     - default → "init"
//  7. Constructs a VideoResponse with the video data and stream URL.
//  8. Returns the response as JSON with HTTP 200 OK.
//
// The response includes a StreamURL field pointing to the HLS master playlist
// for the video: /api/stream/{id}/master.m3u8.
func GetVideoHandler(storage *sqlite.Storage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/video/")
		id = strings.TrimSpace(id)

		if id == "" {
			writeJSONError(w, http.StatusBadRequest, "missing video id")
			return
		}

		v, err := storage.GetVideo(id)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}

		if v == nil {
			writeJSONError(w, http.StatusNotFound, "video not found")
			return
		}

		// --- FIX: гарантируем stage ---
		stage := v.Stage
		if stage == "" {
			switch v.Status {
			case "processing":
				stage = "init"
			case "ready":
				stage = "done"
			case "error":
				stage = "error"
			default:
				stage = "init"
			}
		}

		resp := VideoResponse{
			ID:          v.ID,
			Title:       v.Title,
			Status:      v.Status,
			Thumbnail:   v.Thumbnail,
			Description: v.Description,
			Progress:    v.Progress,
			Stage:       stage,
			StreamURL:   "/api/stream/" + v.ID + "/master.m3u8",
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}
}

func DeleteVideoHandler(storage *sqlite.Storage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {

		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		id := strings.TrimPrefix(r.URL.Path, "/api/delete/")
		if id == "" {
			writeJSONError(w, http.StatusBadRequest, "missing video id")
			return
		}

		// удаляем запись из БД
		err := storage.DeleteVideo(id)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to delete video")
			log.Println(err)
			return
		}

		// путь к папке видео
		videoDir := filepath.Join(VIDEOPATH, id)

		// удаляем папку с файлами
		err = os.RemoveAll(videoDir)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to delete video files")
			log.Println(err)
			return
		}
		log.Println("video with id: ", id, " deleted, path: ", videoDir)

		w.WriteHeader(http.StatusNoContent)
	}
}

func Stream(w http.ResponseWriter, r *http.Request) {

	// ============================================
	// 1. Разрешаем только GET и HEAD
	// ============================================

	if r.Method != http.MethodGet &&
		r.Method != http.MethodHead {

		w.Header().Set(
			"Allow",
			"GET, HEAD",
		)

		http.Error(
			w,
			"method not allowed",
			http.StatusMethodNotAllowed,
		)

		return
	}

	const prefix = "/api/stream/"

	// ============================================
	// 2. Проверяем маршрут
	// ============================================

	if !strings.HasPrefix(
		r.URL.Path,
		prefix,
	) {
		http.NotFound(
			w,
			r,
		)
		return
	}

	// ============================================
	// 3. Получаем относительный URL path
	// ============================================

	rel := strings.TrimPrefix(
		r.URL.Path,
		prefix,
	)

	if rel == "" {
		http.NotFound(
			w,
			r,
		)
		return
	}

	// ============================================
	// 4. Нормализуем URL path
	//
	// Используем path, а не filepath,
	// потому что URL всегда использует "/".
	// ============================================

	rel = path.Clean(rel)

	if rel == "." ||
		rel == "/" ||
		rel == "" {

		http.NotFound(
			w,
			r,
		)
		return
	}

	// ============================================
	// 5. Абсолютный путь запрещён
	// ============================================

	if strings.HasPrefix(
		rel,
		"/",
	) {
		http.Error(
			w,
			"forbidden",
			http.StatusForbidden,
		)
		return
	}

	// ============================================
	// 6. Базовая директория
	// ============================================

	base, err := filepath.Abs(
		VIDEOPATH,
	)

	if err != nil {
		log.Println(
			"cannot resolve VIDEOPATH:",
			err,
		)

		http.Error(
			w,
			"internal server error",
			http.StatusInternalServerError,
		)

		return
	}

	base = filepath.Clean(base)

	// ============================================
	// 7. Преобразуем URL path в filesystem path
	// ============================================

	full := filepath.Join(
		base,
		filepath.FromSlash(rel),
	)

	full = filepath.Clean(full)

	// ============================================
	// 8. Защита от path traversal
	//
	// full обязательно должен находиться
	// внутри VIDEOPATH.
	// ============================================

	relCheck, err := filepath.Rel(
		base,
		full,
	)

	if err != nil {
		http.Error(
			w,
			"forbidden",
			http.StatusForbidden,
		)
		return
	}

	if relCheck == ".." ||
		strings.HasPrefix(
			relCheck,
			".."+string(os.PathSeparator),
		) {

		http.Error(
			w,
			"forbidden",
			http.StatusForbidden,
		)
		return
	}

	// ============================================
	// 9. Проверяем файл
	// ============================================

	info, err := os.Stat(full)

	if err != nil {

		if os.IsNotExist(err) {
			http.NotFound(
				w,
				r,
			)
			return
		}

		log.Println(
			"stat error:",
			err,
		)

		http.Error(
			w,
			"internal server error",
			http.StatusInternalServerError,
		)

		return
	}

	// ============================================
	// 10. Директории запрещены
	// ============================================

	if info.IsDir() {
		http.NotFound(
			w,
			r,
		)
		return
	}

	// ============================================
	// 11. Разрешённые расширения
	// ============================================

	ext := strings.ToLower(
		filepath.Ext(info.Name()),
	)

	switch ext {

	case ".m3u8",
		".m4s",
		".mp4",
		".webm",
		".mov",
		".mkv",
		".mp3",
		".ts",
		".jpg",
		".jpeg",
		".png",
		".webp":

		// разрешено

	default:

		http.Error(
			w,
			"unsupported file type",
			http.StatusForbidden,
		)

		return
	}

	// ============================================
	// 12. MIME type
	// ============================================

	switch ext {

	case ".m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	case ".m4s":
		w.Header().Set("Content-Type", "video/iso.segment")
	case ".mp4":
		w.Header().Set("Content-Type", "video/mp4")
	case ".webm":
		w.Header().Set("Content-Type", "video/webm")
	case ".mov":
		w.Header().Set("Content-Type", "video/quicktime")
	case ".mkv":
		w.Header().Set("Content-Type", "video/x-matroska")
	case ".mp3":
		w.Header().Set("Content-Type", "audio/mpeg")
	case ".ts":
		w.Header().Set("Content-Type", "video/mp2t")
	case ".jpg", ".jpeg":
		w.Header().Set("Content-Type", "image/jpeg")
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	case ".webp":
		w.Header().Set("Content-Type", "image/webp")
	}

	// ============================================
	// 13. Range requests
	// ============================================

	w.Header().Set("Accept-Ranges", "bytes")

	// ============================================
	// 14. Cache
	//
	// Для сегментов и init.mp4 можно использовать
	// длительный cache, так как после генерации
	// они уже не меняются.
	//
	// Но playlist лучше не кешировать надолго.
	// ============================================

	if ext == ".m3u8" {
		w.Header().Set("Cache-Control", "no-cache")

	} else {

		w.Header().Set(
			"Cache-Control",
			"public, max-age=31536000, immutable",
		)
	}

	// ============================================
	// 15. Открываем файл
	// ============================================

	f, err := os.Open(full)

	if err != nil {

		if os.IsNotExist(err) {
			http.NotFound(w, r)
			return
		}

		log.Println("open stream file error:", err)

		http.Error(w, "internal server error", http.StatusInternalServerError)

		return
	}

	defer f.Close()

	// ============================================
	// 16. Отдаём файл
	// ============================================

	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

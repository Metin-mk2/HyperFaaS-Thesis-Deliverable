package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	imageDir       = "imageDir"
	jitDir         = "JIT"
	aotDir         = "AoT"
	nativeDir      = "native"
	interpreterDir = "Interpreter"
)

type FileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type ListResponse struct {
	JIT         []FileInfo `json:"JIT"`
	AoT         []FileInfo `json:"AoT"`
	Native      []FileInfo `json:"native"`
	Interpreter []FileInfo `json:"Interpreter"`
}

func main() {

	dirs := []string{
		filepath.Join(imageDir, jitDir),
		filepath.Join(imageDir, aotDir),
		filepath.Join(imageDir, nativeDir),
		filepath.Join(imageDir, interpreterDir),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0755); err != nil {
			log.Fatalf("failed to create storage directory %s: %v", dir, err)
		}
	}

	http.HandleFunc("/upload/", handleUpload)
	http.HandleFunc("/delete", handleDeleteAll)
	http.HandleFunc("/image/", handleImage)

	port := os.Getenv("IMAGE_STORE_PORT")
	if port == "" {
		port = "8080"
	}

	fmt.Printf("Image Store Server starting on port %s...\n", port)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		log.Fatal(err)
	}
}

// POST /upload/{mode}/{fileName}
// Client can upload function binaries to the image store
// We save them according to mode and file name
func handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/upload/"), "/")
	if len(parts) < 2 {
		http.Error(w, "Invalid path format, expected /upload/{type}/{name}", http.StatusBadRequest)
		return
	}
	fileType := parts[0]
	fileName := parts[1]

	var targetDir string
	switch fileType {
	case "JIT":
		targetDir = filepath.Join(imageDir, jitDir)
	case "AoT":
		targetDir = filepath.Join(imageDir, aotDir)
	case "Interpreter":
		targetDir = filepath.Join(imageDir, interpreterDir)
	case "native":
		targetDir = filepath.Join(imageDir, nativeDir)
	default:
		http.Error(w, "Invalid type", http.StatusBadRequest)
		return
	}

	targetPath := filepath.Join(targetDir, fileName)

	out, err := os.Create(targetPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to create file: %v", err), http.StatusInternalServerError)
		return
	}
	defer out.Close()

	n, err := io.Copy(out, r.Body)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to save file: %v", err), http.StatusInternalServerError)
		return
	}

	fmt.Printf("Uploaded %s (%d bytes) to %s\n", fileName, n, fileType)
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "Uploaded %s successfully", fileName)
}

// DELETE /delete
// Deletes all binaries from all directories/modes in image store
func handleDeleteAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	dirs := []string{
		filepath.Join(imageDir, jitDir),
		filepath.Join(imageDir, aotDir),
		filepath.Join(imageDir, nativeDir),
		filepath.Join(imageDir, interpreterDir),
	}

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "Deleted all files successfully")
}

// GET /image
// Client gets all images from image store
// GET /image/{mode}/{filename}
// Client gets specific image from image store
func handleImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/image")
	if path == "" || path == "/" {
		resp := ListResponse{
			JIT:         listFiles(filepath.Join(imageDir, jitDir)),
			AoT:         listFiles(filepath.Join(imageDir, aotDir)),
			Native:      listFiles(filepath.Join(imageDir, nativeDir)),
			Interpreter: listFiles(filepath.Join(imageDir, interpreterDir)),
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
		return
	}

	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) < 2 {
		http.Error(w, "Invalid path format, expected /image/{mode}/{filename}", http.StatusBadRequest)
		return
	}

	dirType := parts[0]
	fileName := parts[1]

	var targetDir string
	if dirType == "JIT" {
		targetDir = filepath.Join(imageDir, jitDir)
	} else if dirType == "AoT" {
		targetDir = filepath.Join(imageDir, aotDir)
	} else if dirType == "Interpreter" {
		targetDir = filepath.Join(imageDir, interpreterDir)
	} else if dirType == "native" || dirType == "so" {
		targetDir = filepath.Join(imageDir, nativeDir)
	} else {
		http.Error(w, "Invalid type", http.StatusBadRequest)
		return
	}

	filePath := filepath.Join(targetDir, fileName)
	http.ServeFile(w, r, filePath)
}

func listFiles(dir string) []FileInfo {
	var files []FileInfo
	entries, err := os.ReadDir(dir)
	if err != nil {
		return files
	}

	for _, entry := range entries {
		info, _ := entry.Info()
		files = append(files, FileInfo{
			Name: entry.Name(),
			Size: info.Size(),
		})
	}
	return files
}

package user

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// extensionDir is where the extension source files live inside the container.
// Overridable via env for local development.
func extensionDir() string {
	if d := os.Getenv("EXTENSION_DIR"); d != "" {
		return d
	}
	return "/app/extension"
}

var (
	extZipMu    sync.Mutex
	extZipBytes []byte
	extZipMtime int64
)

// skipInExtensionZip leaves out what the extension folder holds for
// publishing and development only: Chrome Web Store images, build tools and
// their output, store notes and tests. None of it is part of an install.
func skipInExtensionZip(rel string, isDir bool) bool {
	rel = filepath.ToSlash(rel)
	if isDir {
		return rel == "store-assets" || rel == "tools" || rel == "dist"
	}
	base := filepath.Base(rel)
	return base == "STORE.md" || base == ".gitignore" || strings.HasSuffix(base, ".test.mjs")
}

// buildExtensionZip walks extensionDir() and returns a zip whose entries are
// rooted at "extension/". Result is cached and invalidated when any file's
// mtime changes — so rebuilt images automatically serve fresh files.
func buildExtensionZip() ([]byte, error) {
	root := extensionDir()

	var latest int64
	err := filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if t := info.ModTime().Unix(); t > latest {
			latest = t
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	extZipMu.Lock()
	defer extZipMu.Unlock()
	if extZipBytes != nil && latest == extZipMtime {
		return extZipBytes, nil
	}

	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if skipInExtensionZip(rel, info.IsDir()) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		zipPath := "extension/" + filepath.ToSlash(rel)
		if info.IsDir() {
			_, err := w.Create(zipPath + "/")
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = zipPath
		hdr.Method = zip.Deflate
		fw, err := w.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(fw, f)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}

	extZipBytes = buf.Bytes()
	extZipMtime = latest
	return extZipBytes, nil
}

func extensionDownloadHandler(c *gin.Context) {
	if _, err := os.Stat(extensionDir()); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "extension bundle not available"})
		return
	}
	data, err := buildExtensionZip()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("extension zip: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build extension bundle"})
		return
	}
	name := "amberglow-extension.zip"
	c.Header("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `"`, "")+`"`)
	c.Data(http.StatusOK, "application/zip", data)
}

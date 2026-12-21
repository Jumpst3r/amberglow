package user

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// ── Chunked Zotero export upload ─────────────────────────────────────────────
//
// A Zotero export with its PDFs runs to hundreds of megabytes, more than one
// request may carry: an edge proxy in front of the API can cap request bodies
// (commonly at 100 MB) before they reach it. So the web app sends the export
// in pieces:
//
//	POST /import-zotero/uploads                       {file_name, size} → {upload_id, chunk_size, chunks}
//	PUT  /import-zotero/uploads/:id/chunks/:index     raw bytes of piece index (0-based)
//	POST /import-zotero/uploads/:id/complete          the import options form → 202 {job_id}
//
// Pieces can be sent in any order and retried; sending one again replaces it.
// Complete assembles the export and starts the same job as /import-zotero.
//
// The upload id is a token signed for the account that started the upload: it
// carries the upload's random id, total size, extension and expiry, so any
// replica can check a piece without shared state. Where the export goes:
//
//   - With blob storage, each piece is staged as a block of the export's blob,
//     and complete commits the block list. Works across replicas; blocks never
//     committed are eventually discarded by the store.
//   - Without it (single host, dev), each piece is written at its offset into
//     the staged file the worker will read. This process tracks those uploads,
//     one per account, and deletes one left idle for zoteroUploadIdleTTL.

// zoteroChunkBytes is the size of every piece but the last: well under the
// edge's request cap, and small enough that a retried piece costs little.
const zoteroChunkBytes int64 = 32 << 20

// zoteroUploadTTL is how long an upload id stays valid after it is issued.
const zoteroUploadTTL = 24 * time.Hour

// zoteroUploadIdleTTL is how long a local upload may sit without a piece
// arriving before its partial file is deleted.
const zoteroUploadIdleTTL = 2 * time.Hour

// ── Upload token ─────────────────────────────────────────────────────────────

// zoteroUpload is what an upload id says about its upload.
type zoteroUpload struct {
	id      uuid.UUID
	size    int64
	ext     string
	expires time.Time
}

func (u zoteroUpload) chunks() int {
	return int((u.size + zoteroChunkBytes - 1) / zoteroChunkBytes)
}

// chunkLen is the exact length piece index must have.
func (u zoteroUpload) chunkLen(index int) int64 {
	start := int64(index) * zoteroChunkBytes
	return min(zoteroChunkBytes, u.size-start)
}

// token layout: 16-byte id, 8-byte size, 8-byte expiry (unix seconds),
// 1-byte extension code, then a 16-byte MAC over the account and all of that.
// The account is in the MAC, not the token, so the token carries no address
// into access logs.
const (
	zoteroTokenPayload = 16 + 8 + 8 + 1
	zoteroTokenMAC     = 16
)

var zoteroExtCodes = map[string]byte{".zip": 1, ".rdf": 2}

var errBadUploadToken = errors.New("invalid upload id")

func zoteroUploadKey() []byte {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return nil
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("zotero-upload-v1"))
	return m.Sum(nil)
}

func zoteroUploadMAC(key []byte, userID string, payload []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(userID))
	m.Write([]byte{0})
	m.Write(payload)
	return m.Sum(nil)[:zoteroTokenMAC]
}

func makeZoteroUploadToken(userID string, u zoteroUpload) (string, error) {
	key := zoteroUploadKey()
	code, ok := zoteroExtCodes[u.ext]
	if key == nil || !ok {
		return "", errBadUploadToken
	}
	b := make([]byte, 0, zoteroTokenPayload+zoteroTokenMAC)
	b = append(b, u.id[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(u.size))
	b = binary.BigEndian.AppendUint64(b, uint64(u.expires.Unix()))
	b = append(b, code)
	b = append(b, zoteroUploadMAC(key, userID, b)...)
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// parseZoteroUploadToken checks a token was issued to userID and has not
// expired, and returns what it says.
func parseZoteroUploadToken(userID, token string, now time.Time) (zoteroUpload, error) {
	key := zoteroUploadKey()
	b, err := base64.RawURLEncoding.DecodeString(token)
	if key == nil || err != nil || len(b) != zoteroTokenPayload+zoteroTokenMAC {
		return zoteroUpload{}, errBadUploadToken
	}
	payload, mac := b[:zoteroTokenPayload], b[zoteroTokenPayload:]
	if !hmac.Equal(mac, zoteroUploadMAC(key, userID, payload)) {
		return zoteroUpload{}, errBadUploadToken
	}
	var u zoteroUpload
	copy(u.id[:], payload[:16])
	u.size = int64(binary.BigEndian.Uint64(payload[16:24]))
	u.expires = time.Unix(int64(binary.BigEndian.Uint64(payload[24:32])), 0)
	for ext, code := range zoteroExtCodes {
		if code == payload[32] {
			u.ext = ext
		}
	}
	if u.ext == "" || u.size <= 0 || u.size > maxZoteroImportBytes {
		return zoteroUpload{}, errBadUploadToken
	}
	if !now.Before(u.expires) {
		return zoteroUpload{}, errors.New("upload expired")
	}
	return u, nil
}

// ── Local uploads (no blob storage) ──────────────────────────────────────────

type localZoteroUpload struct {
	userID   string
	path     string
	received []bool
	writing  int
	closed   bool
	touched  time.Time
}

var localZoteroUploads = struct {
	sync.Mutex
	m       map[uuid.UUID]*localZoteroUpload
	sweeper sync.Once
}{m: map[uuid.UUID]*localZoteroUpload{}}

// dropLocalZoteroUpload forgets an upload and deletes its file. Caller holds
// the lock. A piece still being written goes to the unlinked file.
func dropLocalZoteroUpload(id uuid.UUID, up *localZoteroUpload) {
	up.closed = true
	delete(localZoteroUploads.m, id)
	_ = os.Remove(up.path)
}

func sweepLocalZoteroUploads(now time.Time) {
	localZoteroUploads.Lock()
	defer localZoteroUploads.Unlock()
	for id, up := range localZoteroUploads.m {
		if up.writing == 0 && now.Sub(up.touched) > zoteroUploadIdleTTL {
			dropLocalZoteroUpload(id, up)
		}
	}
}

// beginLocalZoteroUpload creates the staged file for a new upload, replacing
// any upload the account still had open.
func beginLocalZoteroUpload(userID string, u zoteroUpload) error {
	localZoteroUploads.sweeper.Do(func() {
		go func() {
			for now := range time.Tick(10 * time.Minute) {
				sweepLocalZoteroUploads(now)
			}
		}()
	})
	path, err := zoteroStagedPath(u.id.String(), u.ext)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = f.Truncate(u.size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}

	localZoteroUploads.Lock()
	defer localZoteroUploads.Unlock()
	for id, up := range localZoteroUploads.m {
		if up.userID == userID {
			dropLocalZoteroUpload(id, up)
		}
	}
	localZoteroUploads.m[u.id] = &localZoteroUpload{
		userID:   userID,
		path:     path,
		received: make([]bool, u.chunks()),
		touched:  time.Now(),
	}
	return nil
}

var errUploadGone = errors.New("this upload is no longer open; start the import again")

// writeLocalZoteroChunk writes piece index of an open local upload.
func writeLocalZoteroChunk(userID string, u zoteroUpload, index int, body io.Reader) (int64, error) {
	localZoteroUploads.Lock()
	up := localZoteroUploads.m[u.id]
	if up == nil || up.closed || up.userID != userID {
		localZoteroUploads.Unlock()
		return 0, errUploadGone
	}
	up.writing++
	up.touched = time.Now()
	path := up.path
	localZoteroUploads.Unlock()

	n, err := func() (int64, error) {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		// Never past this piece's end: the next piece may already be there.
		w := io.NewOffsetWriter(f, int64(index)*zoteroChunkBytes)
		n, err := io.Copy(w, io.LimitReader(body, u.chunkLen(index)))
		if err != nil {
			return n, err
		}
		if extra, _ := io.ReadFull(body, make([]byte, 1)); extra > 0 {
			return n, errWrongChunkLength
		}
		return n, f.Close()
	}()

	localZoteroUploads.Lock()
	defer localZoteroUploads.Unlock()
	up.writing--
	up.touched = time.Now()
	if up.closed {
		return n, errUploadGone
	}
	if err == nil && n == u.chunkLen(index) {
		up.received[index] = true
	}
	return n, err
}

// finishLocalZoteroUpload hands a fully received local upload over to the
// import, returning its file's path.
func finishLocalZoteroUpload(userID string, u zoteroUpload) (string, []int, error) {
	localZoteroUploads.Lock()
	defer localZoteroUploads.Unlock()
	up := localZoteroUploads.m[u.id]
	if up == nil || up.closed || up.userID != userID {
		return "", nil, errUploadGone
	}
	var missing []int
	for i, ok := range up.received {
		if !ok {
			missing = append(missing, i)
		}
	}
	if len(missing) > 0 || up.writing > 0 {
		return "", missing, nil
	}
	up.closed = true
	delete(localZoteroUploads.m, u.id)
	return up.path, nil, nil
}

// ── Handlers ────────────────────────────────────────────────────────────────

// zoteroUploadStartHandler checks an export's name and size and issues the id
// its pieces are sent under.
func zoteroUploadStartHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var req struct {
		FileName string `json:"file_name"`
		Size     int64  `json:"size"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_name and size are required"})
		return
	}
	ext, ok := zoteroExportExt(req.FileName)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expected a .zip or .rdf Zotero export"})
		return
	}
	if req.Size <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the file is empty"})
		return
	}
	if req.Size > maxZoteroImportBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": zoteroTooLargeMessage, "code": "file_too_large"})
		return
	}
	if !enforceStorageQuota(c, user.Email, 0, 1) {
		return
	}

	u := zoteroUpload{id: uuid.New(), size: req.Size, ext: ext, expires: time.Now().Add(zoteroUploadTTL)}
	token, err := makeZoteroUploadToken(user.Email, u)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start the upload"})
		return
	}
	// An open upload holds its size against the storage limit until it is
	// completed or expires, so several started at once cannot each claim
	// the same room and park gigabytes in staging.
	if !reserveZoteroUpload(c, user.Email, u) {
		return
	}
	if !blob.Enabled() {
		if err := beginLocalZoteroUpload(user.Email, u); err != nil {
			releaseZoteroUpload(c, u)
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to prepare staging directory"})
			return
		}
	}
	c.JSON(http.StatusCreated, gin.H{
		"upload_id":  token,
		"chunk_size": zoteroChunkBytes,
		"chunks":     u.chunks(),
	})
}

// zoteroUploadFromRequest reads the upload id in the path, and checks that
// the upload's storage reservation still holds: an upload completed, or
// expired, takes no more pieces. On failure it has already answered.
func zoteroUploadFromRequest(c *gin.Context, userID string) (zoteroUpload, bool) {
	u, err := parseZoteroUploadToken(userID, c.Param("uploadId"), time.Now())
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown or expired upload; start the import again", "code": "upload_gone"})
		return u, false
	}
	active, err := db.StorageReservationActive(zoteroReservationKey(u), userID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("import-zotero: read upload reservation for %s: %v", logsafe.User(userID), err)
		writeQuotaUnavailable(c)
		return u, false
	}
	if !active {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown or expired upload; start the import again", "code": "upload_gone"})
		return u, false
	}
	return u, true
}

// zoteroReservationKey names an upload's storage reservation.
func zoteroReservationKey(u zoteroUpload) string {
	return "zotero-upload:" + u.id.String()
}

// reserveZoteroUpload sets an upload's size aside against the reader's
// storage limit for as long as its id is valid. On refusal it has answered.
func reserveZoteroUpload(c *gin.Context, userID string, u zoteroUpload) bool {
	_, _ = db.PurgeStorageReservations()
	err := db.ReserveStorage(c.Request.Context(), db.Reservation{
		Key: zoteroReservationKey(u), UserID: userID, Bytes: u.size, TTL: time.Until(u.expires),
	})
	if err == nil {
		return true
	}
	var limitErr *db.StorageLimitError
	if errors.As(err, &limitErr) {
		writeStorageLimitResponse(c, limitErr)
		return false
	}
	logging.Ctx(c.Request.Context()).Errorf("import-zotero: reserve upload for %s: %v", logsafe.User(userID), err)
	writeQuotaUnavailable(c)
	return false
}

// releaseZoteroUpload ends an upload's reservation: it was completed, or
// can no longer be.
func releaseZoteroUpload(c *gin.Context, u zoteroUpload) {
	if err := db.ReleaseStorageReservation(zoteroReservationKey(u)); err != nil {
		logging.Ctx(c.Request.Context()).Warnf("import-zotero: release upload reservation: %v", err)
	}
}

// zoteroUploadChunkHandler stores one piece of an export.
func zoteroUploadChunkHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	u, ok := zoteroUploadFromRequest(c, user.Email)
	if !ok {
		return
	}
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil || index < 0 || index >= u.chunks() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "chunk index out of range"})
		return
	}
	want := u.chunkLen(index)

	var n int64
	if blob.Enabled() {
		n, err = stageZoteroBlock(c.Request.Context(), u, index, c.Request.Body)
	} else {
		n, err = writeLocalZoteroChunk(user.Email, u, index, c.Request.Body)
	}
	switch {
	case middleware.BodyTooLarge(err):
		middleware.RespondBodyTooLarge(c)
		return
	case errors.Is(err, errUploadGone):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "upload_gone"})
		return
	case errors.Is(err, errWrongChunkLength) || (err == nil && n != want):
		c.JSON(http.StatusBadRequest, gin.H{"error": "chunk " + strconv.Itoa(index) + " must be " + strconv.FormatInt(want, 10) + " bytes"})
		return
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("import-zotero: store chunk %d for %s: %v", index, logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save this part of the upload"})
		return
	}
	c.Status(http.StatusNoContent)
}

var errWrongChunkLength = errors.New("chunk length does not match")

// stageZoteroBlock spools a piece to disk (a store may need to seek it, to
// retry) and stages it as a block of the export's blob.
func stageZoteroBlock(ctx context.Context, u zoteroUpload, index int, body io.Reader) (int64, error) {
	// A name with a full UUID's randomness, as staging requires.
	path := filepath.Join(os.TempDir(), "zotero-chunk-"+uuid.NewString()+".part")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	defer os.Remove(path)
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(body, u.chunkLen(index)+1))
	if err != nil {
		return n, err
	}
	if n != u.chunkLen(index) {
		return n, errWrongChunkLength
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return n, err
	}
	// StageBlock closes the body; the deferred Close then fails harmlessly.
	return n, blob.StageBlock(ctx, zoteroBlobName(u.id.String(), u.ext), index, f)
}

// zoteroUploadCompleteHandler assembles an export from its pieces and starts
// the import, taking the same options form as /import-zotero.
func zoteroUploadCompleteHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	u, ok := zoteroUploadFromRequest(c, user.Email)
	if !ok {
		return
	}
	fileName := c.PostForm("file_name")
	if ext, ok := zoteroExportExt(fileName); !ok || ext != u.ext {
		fileName = "zotero-export" + u.ext
	}
	opts, ok := parseZoteroImportOptions(c, user.Email, fileName, u.ext)
	if !ok {
		return
	}
	// The upload's bytes were set aside when it started; only the document
	// cap is left to check.
	if !enforceDocumentCap(c, user.Email) {
		return
	}

	incomplete := func(missing []int) {
		c.JSON(http.StatusConflict, gin.H{"error": "the upload is missing parts; send them and try again", "code": "upload_incomplete", "missing": missing})
	}

	if blob.Enabled() {
		name := zoteroBlobName(u.id.String(), u.ext)
		size, err := blob.CommitBlocks(c.Request.Context(), name, u.chunks())
		if errors.Is(err, blob.ErrMissingBlocks) {
			incomplete(nil)
			return
		}
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("import-zotero: commit upload for %s: %v", logsafe.User(user.Email), err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save upload"})
			return
		}
		if size != u.size {
			_ = blob.DeletePDF(name)
			releaseZoteroUpload(c, u)
			c.JSON(http.StatusBadRequest, gin.H{"error": "the uploaded file is not the size announced; start the import again"})
			return
		}
		// From here the import's own budget counts what it stores.
		releaseZoteroUpload(c, u)
		startZoteroImport(c, user.Email, user.Name, opts, name, "")
		return
	}

	path, missing, err := finishLocalZoteroUpload(user.Email, u)
	if err != nil {
		releaseZoteroUpload(c, u)
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "upload_gone"})
		return
	}
	if path == "" {
		incomplete(missing)
		return
	}
	releaseZoteroUpload(c, u)
	startZoteroImport(c, user.Email, user.Name, opts, "", path)
}

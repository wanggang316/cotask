package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/storage"
	"github.com/gump/cotask/server/internal/store"
)

// maxAttachment is the size limit of one file.
const maxAttachment = 100 << 20

// attachmentLinkTTL is how long a direct link to a file is valid.
const attachmentLinkTTL = 30 * time.Minute

// newStorage returns the file storage of the configuration: S3 when a
// bucket is set, else a directory of the local disk.
func newStorage(cfg config.Config) storage.Storage {
	if cfg.S3Bucket != "" {
		s3, err := storage.NewS3(storage.S3Config{
			Bucket: cfg.S3Bucket, Prefix: cfg.S3Prefix, Region: cfg.S3Region, Endpoint: cfg.S3Endpoint,
			AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey, SessionToken: cfg.S3Session,
			PathStyle: cfg.S3PathStyle,
		})
		if err == nil {
			return s3
		}
		slog.Error("the S3 storage is not usable; files go to the local disk", "err", err)
	}
	dir := cfg.UploadDir
	if dir == "" {
		// A configuration that was not loaded from the environment.
		dir = filepath.Join(os.TempDir(), "cotask-uploads")
	}
	return storage.NewLocal(dir)
}

// SetStorage replaces the file storage. Tests use it.
func (a *API) SetStorage(s storage.Storage) { a.files = s }

// StorageName names the file storage for a log line.
func (a *API) StorageName() string { return a.files.Describe() }

// authAny accepts the login of a person in the header or in ?token=. A
// browser cannot set a header on the request of an image or a video.
func (a *API) authAny(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			token = r.URL.Query().Get("token")
		}
		userID, err := a.authenticate(r.Context(), token)
		if err != nil {
			writeAuthErr(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userIDKey, userID)))
	})
}

func (a *API) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListAttachments(r.Context(), taskIDFrom(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleUploadAttachment stores one file of a multipart form (field "file")
// and adds it to the room of the task.
func (a *API) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	task, err := a.store.GetTask(r.Context(), taskIDFrom(r))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	by := a.actor(r)
	att, ok := a.receiveFile(w, r, "tasks/"+task.ID, models.Attachment{TaskID: task.ID, CreatedBy: by.By})
	if !ok {
		return
	}
	ev := engine.Event{Type: engine.EventAttachment, Payload: by.Stamp(map[string]any{
		"id": att.ID, "name": att.Name, "contentType": att.ContentType, "size": att.Size,
	})}
	if err := a.engine.Emit(r.Context(), task.ID, ev); err != nil {
		slog.Warn("reconcile", "task", task.ID, "err", err)
	}
	writeJSON(w, http.StatusCreated, att)
}

// handleUploadChannelFile stores one file of a multipart form (field
// "file") for the channel of a project. A message of the channel names it
// after, with fileIds; the bot reads it with `cotask files get`.
func (a *API) handleUploadChannelFile(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	att, ok := a.receiveFile(w, r, "projects/"+projectID+"/channel", models.Attachment{ProjectID: projectID, CreatedBy: a.actor(r).By})
	if !ok {
		return
	}
	writeJSON(w, http.StatusCreated, att)
}

// receiveFile reads the field "file" of a multipart form into the storage,
// under prefix/<id>/<name>, and records it with the task or the project of
// rec. On a failure it writes the error and returns false.
func (a *API) receiveFile(w http.ResponseWriter, r *http.Request, prefix string, rec models.Attachment) (*models.Attachment, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachment+1<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "send the file as multipart/form-data in the field \"file\"")
		return nil, false
	}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			writeErr(w, http.StatusBadRequest, "the form has no field \"file\"")
			return nil, false
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "the upload is not readable or larger than 100 MB")
			return nil, false
		}
		if part.FormName() != "file" {
			continue
		}
		name := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		if name == "" || name == "." || name == "/" {
			name = "file"
		}
		contentType := part.Header.Get("Content-Type")
		if contentType == "" || contentType == "application/octet-stream" {
			if byExt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); byExt != "" {
				contentType = byExt
			} else {
				contentType = "application/octet-stream"
			}
		}
		id := store.NewAttachmentID()
		key := prefix + "/" + id + "/" + name
		counter := &countingReader{r: io.LimitReader(part, maxAttachment+1)}
		if err := a.files.Put(r.Context(), key, counter, -1, contentType); err != nil {
			slog.Error("store an attachment", "err", err)
			writeErr(w, http.StatusBadGateway, "the file storage refused the file: "+err.Error())
			return nil, false
		}
		if counter.n > maxAttachment {
			_ = a.files.Delete(r.Context(), key)
			writeErr(w, http.StatusRequestEntityTooLarge, "a file can have 100 MB at most")
			return nil, false
		}
		rec.ID, rec.Name, rec.ContentType, rec.Size, rec.StorageKey = id, name, contentType, counter.n, key
		att, err := a.store.CreateAttachment(r.Context(), rec)
		if err != nil {
			_ = a.files.Delete(r.Context(), key)
			writeErr(w, http.StatusInternalServerError, err.Error())
			return nil, false
		}
		return att, true
	}
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// handleAttachmentContent serves the content of a file: a redirect to a
// direct link of the storage when it has one, else the bytes.
func (a *API) handleAttachmentContent(w http.ResponseWriter, r *http.Request) {
	att, err := a.store.GetAttachment(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if id := ownerScope(r).TaskID; id != "" && att.TaskID != id {
		allowed, err := a.store.IsReceiptFile(r.Context(), id, att.ID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		if !allowed {
			writeErr(w, http.StatusForbidden, "the file is outside this room")
			return
		}
	}
	link, err := a.files.URL(r.Context(), att.StorageKey, att.Name, att.ContentType, attachmentLinkTTL)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if link != "" {
		w.Header().Set("Cache-Control", "private, max-age=600")
		http.Redirect(w, r, link, http.StatusFound)
		return
	}
	content, err := a.files.Open(r.Context(), att.StorageKey)
	if errors.Is(err, storage.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "the content of the file is missing")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	defer content.Close()
	h := w.Header()
	h.Set("Content-Type", att.ContentType)
	h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": att.Name}))
	h.Set("Cache-Control", "private, max-age=600")
	h.Set("X-Content-Type-Options", "nosniff")
	if seeker, ok := content.(io.ReadSeeker); ok {
		// A video needs range requests.
		http.ServeContent(w, r, "", att.CreatedAt, seeker)
		return
	}
	h.Set("Content-Length", strconv.FormatInt(att.Size, 10))
	_, _ = io.Copy(w, content)
}

func (a *API) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	att, err := a.store.GetAttachment(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if err := a.store.DeleteAttachment(r.Context(), att.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.files.Delete(r.Context(), att.StorageKey); err != nil {
		slog.Warn("delete the content of an attachment", "key", att.StorageKey, "err", err)
	}
	w.WriteHeader(http.StatusNoContent)
}

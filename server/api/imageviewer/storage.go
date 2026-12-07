package imageviewer

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	ErrInvalidName = errors.New("invalid name")
	ErrNotFound    = errors.New("not found")
	ErrConflict    = errors.New("already exists")
)

// CollectionInfo describes a user's image collection folder.
type CollectionInfo struct {
	Name      string `json:"name"`
	ItemCount int    `json:"item_count"`
	UpdatedAt string `json:"updated_at"`
}

// ItemRecord is persisted as <item_id>.result.json inside a collection folder.
type ItemRecord struct {
	ID            string `json:"id"`
	Collection    string `json:"collection"`
	UserID        string `json:"user_id"`
	Model         string `json:"model"`
	Language      string `json:"language,omitempty"`
	ImageFilename string `json:"image_filename"`
	SourceType    string `json:"source_type"`
	SourceURL     string `json:"source_url,omitempty"`
	CreatedAt     string `json:"created_at"`
	Result        any    `json:"result"`
}

func validateSegment(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "", ErrInvalidName
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", ErrInvalidName
	}
	if strings.HasPrefix(name, ".") {
		return "", ErrInvalidName
	}
	return name, nil
}

func userRootDir(homeDir, userID string) (string, error) {
	uid, err := validateSegment(userID)
	if err != nil {
		return "", fmt.Errorf("invalid user id: %w (MID-20261207-59)", ErrInvalidName)
	}
	return filepath.Join(homeDir, uid), nil
}

func collectionDir(homeDir, userID, collection string) (string, string, error) {
	root, err := userRootDir(homeDir, userID)
	if err != nil {
		return "", "", err
	}
	col, err := validateSegment(collection)
	if err != nil {
		return "", "", fmt.Errorf("invalid collection name: %w (MID-20261207-71)", ErrInvalidName)
	}
	return filepath.Join(root, col), col, nil
}

// ListCollections lists all collection directories for userID.
func ListCollections(homeDir, userID string) ([]CollectionInfo, error) {
	root, err := userRootDir(homeDir, userID)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []CollectionInfo{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read user collections dir: %w (MID-20261207-87)", err)
	}
	out := make([]CollectionInfo, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		info, infoErr := entry.Info()
		updatedAt := ""
		if infoErr == nil {
			updatedAt = info.ModTime().UTC().Format(time.RFC3339)
		}
		colPath := filepath.Join(root, entry.Name())
		items, _ := os.ReadDir(colPath)
		count := 0
		for _, it := range items {
			if !it.IsDir() && strings.HasSuffix(it.Name(), ".result.json") {
				count++
			}
		}
		out = append(out, CollectionInfo{
			Name:      entry.Name(),
			ItemCount: count,
			UpdatedAt: updatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// CreateCollection creates a new collection directory for userID.
func CreateCollection(homeDir, userID, name string) (CollectionInfo, error) {
	dir, cleanName, err := collectionDir(homeDir, userID, name)
	if err != nil {
		return CollectionInfo{}, err
	}
	if _, err := os.Stat(dir); err == nil {
		return CollectionInfo{}, fmt.Errorf("collection %q already exists: %w (MID-20261207-125)", cleanName, ErrConflict)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return CollectionInfo{}, fmt.Errorf("create collection dir: %w (MID-20261207-128)", err)
	}
	return CollectionInfo{
		Name:      cleanName,
		ItemCount: 0,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// RenameCollection renames an existing collection directory for userID.
func RenameCollection(homeDir, userID, oldName, newName string) (CollectionInfo, error) {
	oldDir, _, err := collectionDir(homeDir, userID, oldName)
	if err != nil {
		return CollectionInfo{}, err
	}
	newDir, cleanNew, err := collectionDir(homeDir, userID, newName)
	if err != nil {
		return CollectionInfo{}, err
	}
	if _, err := os.Stat(oldDir); os.IsNotExist(err) {
		return CollectionInfo{}, fmt.Errorf("collection not found: %w (MID-20261207-148)", ErrNotFound)
	}
	if oldDir != newDir {
		if _, err := os.Stat(newDir); err == nil {
			return CollectionInfo{}, fmt.Errorf("collection %q already exists: %w (MID-20261207-152)", cleanNew, ErrConflict)
		}
		if err := os.Rename(oldDir, newDir); err != nil {
			return CollectionInfo{}, fmt.Errorf("rename collection dir: %w (MID-20261207-155)", err)
		}
	}
	items, _ := os.ReadDir(newDir)
	count := 0
	for _, it := range items {
		if !it.IsDir() && strings.HasSuffix(it.Name(), ".result.json") {
			count++
		}
	}
	return CollectionInfo{
		Name:      cleanNew,
		ItemCount: count,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// DeleteCollection removes a collection directory and all its files.
func DeleteCollection(homeDir, userID, name string) error {
	dir, _, err := collectionDir(homeDir, userID, name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return fmt.Errorf("collection not found: %w (MID-20261207-178)", ErrNotFound)
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("delete collection dir: %w (MID-20261207-181)", err)
	}
	return nil
}

func newItemID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%s", time.Now().UTC().Format("20060102-150405"), hex.EncodeToString(b[:]))
}

// SaveItem writes the image bytes and result JSON into the collection folder.
func SaveItem(homeDir, userID, collection, ext, model, language, sourceType, sourceURL string, imageBytes []byte, result any) (ItemRecord, error) {
	dir, cleanCol, err := collectionDir(homeDir, userID, collection)
	if err != nil {
		return ItemRecord{}, err
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return ItemRecord{}, fmt.Errorf("collection not found: %w (MID-20261207-200)", ErrNotFound)
	}
	if ext == "" || !strings.HasPrefix(ext, ".") {
		ext = ".jpg"
	}
	itemID := newItemID()
	imgName := itemID + ext
	imgPath := filepath.Join(dir, imgName)
	if err := os.WriteFile(imgPath, imageBytes, 0o644); err != nil {
		return ItemRecord{}, fmt.Errorf("write image file: %w (MID-20261207-209)", err)
	}
	rec := ItemRecord{
		ID:            itemID,
		Collection:    cleanCol,
		UserID:        userID,
		Model:         model,
		Language:      language,
		ImageFilename: imgName,
		SourceType:    sourceType,
		SourceURL:     sourceURL,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		Result:        result,
	}
	metaBytes, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return ItemRecord{}, fmt.Errorf("marshal result json: %w (MID-20261207-225)", err)
	}
	metaPath := filepath.Join(dir, itemID+".result.json")
	if err := os.WriteFile(metaPath, metaBytes, 0o644); err != nil {
		return ItemRecord{}, fmt.Errorf("write result json: %w (MID-20261207-229)", err)
	}
	return rec, nil
}

// ListItems lists all saved ItemRecords in a collection, newest first.
func ListItems(homeDir, userID, collection string) ([]ItemRecord, error) {
	dir, _, err := collectionDir(homeDir, userID, collection)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("collection not found: %w (MID-20261207-242)", ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read collection dir: %w (MID-20261207-245)", err)
	}
	out := make([]ItemRecord, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".result.json") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
		if readErr != nil {
			continue
		}
		var rec ItemRecord
		if unmarshalErr := json.Unmarshal(raw, &rec); unmarshalErr != nil {
			continue
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

// GetItemImagePath returns the absolute path to an item's saved image file.
func GetItemImagePath(homeDir, userID, collection, itemID string) (string, error) {
	dir, _, err := collectionDir(homeDir, userID, collection)
	if err != nil {
		return "", err
	}
	cleanID, err := validateSegment(itemID)
	if err != nil {
		return "", fmt.Errorf("invalid item id: %w (MID-20261207-273)", ErrInvalidName)
	}
	metaPath := filepath.Join(dir, cleanID+".result.json")
	raw, err := os.ReadFile(metaPath)
	if os.IsNotExist(err) {
		return "", fmt.Errorf("item not found: %w (MID-20261207-278)", ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("read item metadata: %w (MID-20261207-281)", err)
	}
	var rec ItemRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return "", fmt.Errorf("parse item metadata: %w (MID-20261207-285)", err)
	}
	imgName, err := validateSegment(rec.ImageFilename)
	if err != nil {
		return "", fmt.Errorf("invalid image filename: %w (MID-20261207-289)", ErrInvalidName)
	}
	imgPath := filepath.Join(dir, imgName)
	if _, err := os.Stat(imgPath); os.IsNotExist(err) {
		return "", fmt.Errorf("image file not found: %w (MID-20261207-293)", ErrNotFound)
	}
	return imgPath, nil
}

// DeleteItem deletes an item's result JSON and image file.
func DeleteItem(homeDir, userID, collection, itemID string) error {
	dir, _, err := collectionDir(homeDir, userID, collection)
	if err != nil {
		return err
	}
	cleanID, err := validateSegment(itemID)
	if err != nil {
		return fmt.Errorf("invalid item id: %w (MID-20261207-306)", ErrInvalidName)
	}
	metaPath := filepath.Join(dir, cleanID+".result.json")
	raw, err := os.ReadFile(metaPath)
	if os.IsNotExist(err) {
		return fmt.Errorf("item not found: %w (MID-20261207-311)", ErrNotFound)
	}
	if err == nil {
		var rec ItemRecord
		if json.Unmarshal(raw, &rec) == nil {
			if imgName, nameErr := validateSegment(rec.ImageFilename); nameErr == nil {
				_ = os.Remove(filepath.Join(dir, imgName))
			}
		}
	}
	if err := os.Remove(metaPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete item metadata: %w (MID-20261207-322)", err)
	}
	return nil
}

package downloader

import (
	"crypto/md5"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Downloader handles file downloads with enhanced features
type Downloader struct {
	timeout      time.Duration
	maxRetries   int
	retryDelay   time.Duration
	cacheDir     string
	progressChan chan ProgressInfo
	mu           sync.RWMutex
}

// FileInfo contains information about a file to download
type FileInfo struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Size     int64  `json:"size,omitempty"`
	Checksum string `json:"checksum,omitempty"`
	HashType string `json:"hash_type,omitempty"` // "md5", "sha256"
}

// ProgressInfo represents download progress information
type ProgressInfo struct {
	FileName        string        `json:"file_name"`
	TotalBytes      int64         `json:"total_bytes"`
	DownloadedBytes int64         `json:"downloaded_bytes"`
	Percentage      float64       `json:"percentage"`
	Speed           float64       `json:"speed_mbps"`
	ETA             time.Duration `json:"eta"`
	Status          string        `json:"status"` // "downloading", "completed", "failed", "verifying"
	Error           error         `json:"error,omitempty"`
	StartTime       time.Time     `json:"start_time"`
	EndTime         time.Time     `json:"end_time,omitempty"`
}

// DownloadResult represents the result of a download operation
type DownloadResult struct {
	FileInfo     FileInfo      `json:"file_info"`
	Success      bool          `json:"success"`
	Error        error         `json:"error,omitempty"`
	ErrorMessage string        `json:"error_message,omitempty"`
	KeptExisting bool          `json:"kept_existing"`
	Attempts     int           `json:"attempts"`
	Duration     time.Duration `json:"duration"`
	BytesWritten int64         `json:"bytes_written"`
	Verified     bool          `json:"verified"`
}

// CacheInfo represents cached file information
type CacheInfo struct {
	FilePath     string    `json:"file_path"`
	LastModified time.Time `json:"last_modified"`
	Size         int64     `json:"size"`
	Checksum     string    `json:"checksum"`
	HashType     string    `json:"hash_type"`
}

// New creates a new enhanced downloader
func New() *Downloader {
	return &Downloader{
		timeout:      15 * time.Second,
		maxRetries:   2,
		retryDelay:   1 * time.Second,
		progressChan: make(chan ProgressInfo, 100),
	}
}

// SetCacheDir sets the cache directory for downloaded files
func (d *Downloader) SetCacheDir(cacheDir string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}

	d.cacheDir = cacheDir
	return nil
}

// SetRetryPolicy sets the retry policy
func (d *Downloader) SetRetryPolicy(maxRetries int, retryDelay time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.maxRetries = maxRetries
	d.retryDelay = retryDelay
}

// GetProgressChannel returns the progress channel
func (d *Downloader) GetProgressChannel() <-chan ProgressInfo {
	return d.progressChan
}

// Download downloads a file with enhanced features
func (d *Downloader) Download(url, filePath string) error {
	fileInfo := FileInfo{
		Name: filepath.Base(filePath),
		URL:  url,
	}

	result := d.DownloadWithProgress(fileInfo, filePath)
	return result.Error
}

// DownloadWithProgress downloads a file safely via a temporary file so existing files are preserved on failure
func (d *Downloader) DownloadWithProgress(fileInfo FileInfo, outputPath string) *DownloadResult {
	hadExisting := FileExists(outputPath)
	result := &DownloadResult{
		FileInfo:     fileInfo,
		Success:      false,
		KeptExisting: hadExisting,
	}

	startTime := time.Now()
	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		result.Error = fmt.Errorf("failed to create output directory: %w", err)
		result.ErrorMessage = result.Error.Error()
		return result
	}

	tempPath := outputPath + ".tmp"

	// Attempt download with retries
	for attempt := 1; attempt <= d.maxRetries; attempt++ {
		result.Attempts = attempt
		_ = os.Remove(tempPath)

		d.sendProgress(ProgressInfo{
			FileName:  fileInfo.Name,
			Status:    "downloading",
			StartTime: startTime,
		})

		err := d.downloadWithProgressTracking(fileInfo, tempPath)
		if err == nil {
			stat, statErr := os.Stat(tempPath)
			if statErr != nil || stat.Size() == 0 {
				err = fmt.Errorf("downloaded file is empty")
			}
		}

		if err == nil && fileInfo.Checksum != "" {
			d.sendProgress(ProgressInfo{
				FileName: fileInfo.Name,
				Status:   "verifying",
			})

			if verified, verifyErr := d.verifyFileIntegrity(tempPath, fileInfo); verifyErr == nil && verified {
				result.Verified = true
			} else {
				err = fmt.Errorf("file verification failed: %w", verifyErr)
			}
		}

		if err == nil {
			if renameErr := replaceFileAtomically(tempPath, outputPath); renameErr != nil {
				err = fmt.Errorf("failed to replace target file: %w", renameErr)
			}
		}

		if err == nil {
			result.Success = true
			result.KeptExisting = false
			result.Error = nil
			result.ErrorMessage = ""
			result.Duration = time.Since(startTime)

			if stat, statErr := os.Stat(outputPath); statErr == nil {
				result.BytesWritten = stat.Size()
			}

			d.sendProgress(ProgressInfo{
				FileName:   fileInfo.Name,
				Status:     "completed",
				Percentage: 100,
				StartTime:  startTime,
				EndTime:    time.Now(),
			})

			return result
		}

		_ = os.Remove(tempPath)
		result.Error = err
		result.ErrorMessage = err.Error()

		d.sendProgress(ProgressInfo{
			FileName:  fileInfo.Name,
			Status:    "failed",
			Error:     err,
			StartTime: startTime,
			EndTime:   time.Now(),
		})

		// Wait before retry (except for last attempt)
		if attempt < d.maxRetries {
			time.Sleep(d.retryDelay)
		}
	}

	result.Duration = time.Since(startTime)
	return result
}

func replaceFileAtomically(tempPath, outputPath string) error {
	if err := os.Rename(tempPath, outputPath); err == nil {
		return nil
	}

	// Fallback on Windows if target exists and Rename fails across states
	backupPath := outputPath + ".bak"
	_ = os.Remove(backupPath)
	hadOld := FileExists(outputPath)
	if hadOld {
		if err := os.Rename(outputPath, backupPath); err != nil {
			return err
		}
	}

	if err := os.Rename(tempPath, outputPath); err != nil {
		if hadOld {
			_ = os.Rename(backupPath, outputPath)
		}
		return err
	}

	if hadOld {
		_ = os.Remove(backupPath)
	}
	return nil
}

// downloadWithProgressTracking downloads a file with real-time progress tracking
func (d *Downloader) downloadWithProgressTracking(fileInfo FileInfo, outputPath string) error {
	client := &http.Client{
		Timeout: d.timeout,
	}

	resp, err := client.Get(fileInfo.URL)
	if err != nil {
		return fmt.Errorf("failed to start download: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with status %d", resp.StatusCode)
	}

	// Get content length
	contentLength := resp.ContentLength
	if contentLength <= 0 && fileInfo.Size > 0 {
		contentLength = fileInfo.Size
	}

	// Create output file
	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer file.Close()

	// Track progress
	var downloaded int64
	startTime := time.Now()
	lastProgressTime := startTime

	// Create a progress reader
	progressReader := &progressReader{
		reader: resp.Body,
		onProgress: func(bytesRead int64) {
			downloaded += bytesRead

			now := time.Now()
			if now.Sub(lastProgressTime) >= 500*time.Millisecond || downloaded == contentLength {
				elapsed := now.Sub(startTime).Seconds()

				var percentage float64
				var eta time.Duration
				var speed float64

				if contentLength > 0 {
					percentage = float64(downloaded) / float64(contentLength) * 100
					if elapsed > 0 {
						speed = float64(downloaded) / elapsed / 1024 / 1024 * 8 // Mbps
						if downloaded > 0 {
							remainingBytes := contentLength - downloaded
							eta = time.Duration(float64(remainingBytes)/(float64(downloaded)/elapsed)) * time.Second
						}
					}
				}

				d.sendProgress(ProgressInfo{
					FileName:        fileInfo.Name,
					TotalBytes:      contentLength,
					DownloadedBytes: downloaded,
					Percentage:      percentage,
					Speed:           speed,
					ETA:             eta,
					Status:          "downloading",
					StartTime:       startTime,
				})

				lastProgressTime = now
			}
		},
	}

	// Copy with progress tracking
	_, err = io.Copy(file, progressReader)
	if err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}

	return nil
}

// verifyFileIntegrity verifies file integrity using checksum
func (d *Downloader) verifyFileIntegrity(filePath string, fileInfo FileInfo) (bool, error) {
	if fileInfo.Checksum == "" {
		return true, nil // No checksum to verify
	}

	file, err := os.Open(filePath)
	if err != nil {
		return false, fmt.Errorf("failed to open file for verification: %w", err)
	}
	defer file.Close()

	var hasher hash.Hash
	switch fileInfo.HashType {
	case "sha256":
		hasher = sha256.New()
	case "md5":
		hasher = md5.New()
	default:
		hasher = sha256.New() // Default to SHA256
	}

	if _, err := io.Copy(hasher, file); err != nil {
		return false, fmt.Errorf("failed to calculate checksum: %w", err)
	}

	calculatedChecksum := fmt.Sprintf("%x", hasher.Sum(nil))
	return calculatedChecksum == fileInfo.Checksum, nil
}

// checkCache checks if a file exists in cache and is valid
func (d *Downloader) checkCache(fileInfo FileInfo) (bool, error) {
	if d.cacheDir == "" {
		return false, fmt.Errorf("cache directory not set")
	}

	cachedPath := filepath.Join(d.cacheDir, fileInfo.Name)

	// Check if cached file exists
	stat, err := os.Stat(cachedPath)
	if err != nil {
		return false, err
	}

	// Check size if provided
	if fileInfo.Size > 0 && stat.Size() != fileInfo.Size {
		return false, fmt.Errorf("cached file size mismatch")
	}

	// Verify checksum if provided
	if fileInfo.Checksum != "" {
		verified, err := d.verifyFileIntegrity(cachedPath, fileInfo)
		if err != nil || !verified {
			return false, fmt.Errorf("cached file verification failed")
		}
	}

	return true, nil
}

// cacheFile copies a file to cache directory (deprecated - no longer used)
// Kept for backward compatibility but not called in new flow
func (d *Downloader) cacheFile(fileInfo FileInfo, sourcePath string) error {
	if d.cacheDir == "" {
		return nil // No cache directory set
	}

	cachedPath := filepath.Join(d.cacheDir, fileInfo.Name)
	return d.copyFile(sourcePath, cachedPath)
}

// copyFile copies a file from source to destination
func (d *Downloader) copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	// Create destination directory if needed
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}

	destFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destFile.Close()

	_, err = io.Copy(destFile, sourceFile)
	return err
}

// sendProgress sends progress information to the channel
func (d *Downloader) sendProgress(progress ProgressInfo) {
	select {
	case d.progressChan <- progress:
	default:
		// Channel is full, skip this progress update
	}
}

// DownloadFiles downloads multiple files with progress tracking
func (d *Downloader) DownloadFiles(files []FileInfo, outputDir string) error {
	results := d.DownloadFilesDetailed(files, outputDir)
	for _, r := range results {
		if !r.Success && r.Error != nil {
			return r.Error
		}
	}
	return nil
}

// DownloadFilesDetailed downloads all files concurrently and returns per-file results,
// preserving any existing file when its download fails
func (d *Downloader) DownloadFilesDetailed(files []FileInfo, outputDir string) []*DownloadResult {
	results := make([]*DownloadResult, len(files))
	var wg sync.WaitGroup

	for idx, file := range files {
		wg.Add(1)
		go func(i int, f FileInfo) {
			defer wg.Done()
			filePath := filepath.Join(outputDir, f.Name)
			fmt.Printf("Downloading %s to %s...\n", f.Name, filePath)

			result := d.DownloadWithProgress(f, filePath)
			results[i] = result

			if result.Success {
				fmt.Printf("Downloaded %s successfully (attempts: %d, duration: %v, bytes: %d)\n",
					f.Name, result.Attempts, result.Duration, result.BytesWritten)
			} else {
				fmt.Printf("Failed to download %s after %d attempts (kept_existing=%t): %v\n",
					f.Name, result.Attempts, result.KeptExisting, result.Error)
			}
		}(idx, file)
	}

	wg.Wait()
	return results
}

// progressReader wraps an io.Reader to track progress
type progressReader struct {
	reader     io.Reader
	onProgress func(int64)
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.reader.Read(p)
	if n > 0 && pr.onProgress != nil {
		pr.onProgress(int64(n))
	}
	return n, err
}

// GetDefaultFiles returns the default files to download
func GetDefaultFiles() []FileInfo {
	return []FileInfo{
		{
			Name: "ips-v4.txt",
			URL:  "https://www.baipiao.eu.org/cloudflare/ips-v4",
		},
		{
			Name: "ips-v6.txt",
			URL:  "https://www.baipiao.eu.org/cloudflare/ips-v6",
		},
		{
			Name: "colo.txt",
			URL:  "https://www.baipiao.eu.org/cloudflare/colo",
		},
		{
			Name: "url.txt",
			URL:  "https://www.baipiao.eu.org/cloudflare/url",
		},
	}
}

// GetFilesFromConfig returns files to download from configuration
func GetFilesFromConfig(urls map[string]string) []FileInfo {
	var files []FileInfo
	for name, url := range urls {
		files = append(files, FileInfo{
			Name: name,
			URL:  url,
		})
	}
	return files
}

// FileExists checks if a file exists
func FileExists(filepath string) bool {
	_, err := os.Stat(filepath)
	return err == nil
}

// GetMissingFiles returns list of missing files
func GetMissingFiles(outputDir string) []FileInfo {
	allFiles := GetDefaultFiles()
	var missing []FileInfo

	for _, file := range allFiles {
		filePath := filepath.Join(outputDir, file.Name)
		if !FileExists(filePath) {
			missing = append(missing, file)
		}
	}

	return missing
}

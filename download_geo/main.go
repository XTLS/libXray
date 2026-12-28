package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	libXray "github.com/xtls/libxray"
	"github.com/xtls/libxray/nodep"
)

type invokeResponseEnvelope struct {
	Success bool   `json:"success"`
	Err     string `json:"error,omitempty"`
}

func ensureDir(dir string) error {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := os.Mkdir(dir, os.ModePerm); err != nil {
			return err
		}
	}
	return nil
}

func downloadFileIfNotExists(url string, writePath string) error {
	if _, err := os.Stat(writePath); err == nil {
		fmt.Printf("File already exists: %s, skipping download.\n", writePath)
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	client := http.Client{}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", filepath.Base(writePath), resp.Status)
	}

	// A later build skips any file at writePath, so publish only a complete download.
	tmp, err := os.CreateTemp(filepath.Dir(writePath), ".geo-*.tmp")
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			os.Remove(tmp.Name())
		}
	}()

	n, writeErr := io.Copy(tmp, resp.Body)
	if writeErr == nil && n > 0 {
		// CreateTemp uses 0600. Packagers preserve the mode of the published data files.
		writeErr = tmp.Chmod(0o644)
	}
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n == 0 {
		return fmt.Errorf("download %s: empty response", filepath.Base(writePath))
	}
	if err := os.Rename(tmp.Name(), writePath); err != nil {
		return err
	}
	published = true
	return nil
}

func saveTimestamp(datDir string, fileName string) error {
	ts := time.Now().Unix()
	tsText := strconv.FormatInt(ts, 10)
	tsPath := path.Join(datDir, fileName)
	return nodep.WriteText(tsText, tsPath)
}

func parseInvokeResponse(text string) (invokeResponseEnvelope, error) {
	var response invokeResponseEnvelope
	err := json.Unmarshal([]byte(text), &response)
	return response, err
}

func makeLoadGeoDataRequest(datDir string, name string, geoType string) (string, error) {
	payload, err := json.Marshal(&libXray.CountGeoDataRequest{
		Name:    name,
		GeoType: geoType,
		DatDir:  datDir,
	})
	if err != nil {
		return "", err
	}
	request := libXray.LibXrayInvokeRequest{
		APIVersion: libXray.LibXrayAPIVersion,
		Method:     libXray.LibXrayMethodCountGeoData,
		Payload:    payload,
	}
	data, err := json.Marshal(&request)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func downloadDat(url string, datDir string, fileName string, geoType string) {
	datFile := fmt.Sprintf("%s.dat", fileName)
	geositePath := path.Join(datDir, datFile)
	err := downloadFileIfNotExists(url, geositePath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	geoReq, err := makeLoadGeoDataRequest(datDir, fileName, geoType)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	res := libXray.Invoke(geoReq)
	resp, err := parseInvokeResponse(res)
	if err != nil || !resp.Success {
		fmt.Println("Failed to load geosite:", url, res, resp.Err)
		os.Exit(1)
	}
}

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	datDir := path.Join(cwd, "dat")
	err = ensureDir(datDir)
	if err != nil {
		fmt.Println("Failed to ensure directory:", err)
		os.Exit(1)
	}

	// Download geosite.dat
	downloadDat("https://github.com/v2fly/domain-list-community/releases/latest/download/dlc.dat", datDir, "geosite", "domain")
	// Download geoip.dat
	downloadDat("https://github.com/v2fly/geoip/releases/latest/download/geoip.dat", datDir, "geoip", "ip")

	// Save timestamp
	err = saveTimestamp(datDir, "timestamp.txt")
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	fmt.Println("Geo data setup completed successfully.")
}

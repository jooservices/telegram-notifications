package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// proofState deliberately stores no bot token, application hash, or message text.
type proofState struct {
	RandomID  int64     `json:"random_id"`
	Target    string    `json:"target"`
	TextHash  string    `json:"text_sha256"`
	CreatedAt time.Time `json:"created_at"`
}

func statePath(dir string) string { return filepath.Join(dir, "proof.json") }

func createState(dir, target, message string) (proofState, error) {
	if dir == "" || target == "" || message == "" {
		return proofState{}, errors.New("state directory, target and text are required")
	}
	if err := privateDir(dir); err != nil {
		return proofState{}, err
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return proofState{}, err
	}
	id := int64(binary.BigEndian.Uint64(raw[:]) & 0x7fffffffffffffff)
	if id == 0 {
		id = 1
	}
	state := proofState{RandomID: id, Target: target, TextHash: digest(message), CreatedAt: time.Now().UTC()}
	file, err := os.OpenFile(statePath(dir), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return proofState{}, err
	}
	defer file.Close()
	if err := json.NewEncoder(file).Encode(state); err != nil {
		return proofState{}, err
	}
	if err := file.Sync(); err != nil {
		return proofState{}, err
	}
	return state, nil
}

func privateDir(dir string) error {
	if dir == "" {
		return errors.New("private directory is required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("proof directory must be private")
	}
	return nil
}

func loadState(dir, target, message string) (proofState, error) {
	file, err := os.Open(statePath(dir))
	if err != nil {
		return proofState{}, err
	}
	defer file.Close()
	var state proofState
	if err := json.NewDecoder(file).Decode(&state); err != nil {
		return proofState{}, err
	}
	if state.RandomID == 0 || state.Target != target || state.TextHash != digest(message) {
		return proofState{}, errors.New("proof state does not match target and text")
	}
	return state, nil
}

func digest(message string) string {
	sum := sha256.Sum256([]byte(message))
	return hex.EncodeToString(sum[:])
}

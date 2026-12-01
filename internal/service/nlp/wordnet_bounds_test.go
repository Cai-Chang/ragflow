package nlp

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestWordNetShortRecordReturnsErrorInsteadOfPanic(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.noun"), []byte("bad\n"), 0600); err != nil {
		t.Fatal(err)
	}
	wn := &WordNet{wordNetDir: dir, dataFileCache: map[string]*os.File{}, fileMutexes: map[string]*sync.Mutex{}}
	defer wn.Close()
	if _, err := wn.synsetFromPosAndOffset(NOUN, 0); err == nil {
		t.Fatal("short dictionary record accepted")
	}
}

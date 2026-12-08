package session

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = ginkgo.Describe("Store", func() {
	var store *Store

	ginkgo.BeforeEach(func() {
		store = NewStore(ginkgo.GinkgoT().TempDir())
	})

	ginkgo.It("creates sessions with unique ids", func() {
		a, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		b, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		Expect(a.ID).NotTo(Equal(b.ID))
		Expect(a.ID).To(HavePrefix("s"))
	})

	ginkgo.It("round-trips state through save and load", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		st.Entries = append(st.Entries, &Entry{Kind: "stmt", Source: "x := 1", Defined: map[string]string{"x": "int"}})
		Expect(store.Save(st)).To(Succeed())

		loaded, err := store.Load(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(HaveLen(1))
		Expect(loaded.Entries[0].Source).To(Equal("x := 1"))
	})

	ginkgo.It("returns a helpful error for unknown sessions", func() {
		_, err := store.Load("snope")
		Expect(err).To(MatchError(ContainSubstring("replai session start")))
	})

	ginkgo.It("mutates state under WithLock and persists the result", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		Expect(store.WithLock(st.ID, func(s *State) error {
			s.Entries = append(s.Entries, &Entry{Kind: "stmt", Source: "y := 2"})
			return nil
		})).To(Succeed())

		loaded, err := store.Load(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(HaveLen(1))
	})

	ginkgo.It("appends and reads log records", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		rec := &LogRecord{Time: time.Now().UTC(), Input: "1+1", Output: json.RawMessage(`{"ok":true}`)}
		Expect(store.AppendLog(st.ID, rec)).To(Succeed())
		Expect(store.AppendLog(st.ID, rec)).To(Succeed())

		records, err := store.ReadLog(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(records).To(HaveLen(2))
	})

	ginkgo.It("saves state and appends a log record under one lock", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		Expect(store.WithLockAndLog(st.ID, func(s *State) (*LogRecord, error) {
			s.Entries = append(s.Entries, &Entry{Kind: "stmt", Source: "z := 3"})
			return &LogRecord{Time: time.Now().UTC(), Input: "z := 3", Output: json.RawMessage(`{"ok":true}`)}, nil
		})).To(Succeed())

		loaded, err := store.Load(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(HaveLen(1))
		records, err := store.ReadLog(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(records).To(HaveLen(1))
	})

	ginkgo.It("deletes session files", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		Expect(store.Delete(st.ID)).To(Succeed())
		_, err = store.Load(st.ID)
		Expect(err).To(HaveOccurred())
	})

	ginkgo.It("reports deleting an unknown session", func() {
		Expect(store.Delete("snope")).To(MatchError(ContainSubstring("not found")))
	})
	ginkgo.It("keeps both state and history unchanged when log append fails", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		logPath := filepath.Join(store.Dir, st.ID+".jsonl")
		Expect(os.Mkdir(logPath, 0o700)).To(Succeed())

		err = store.WithLockAndLog(st.ID, func(current *State) (*LogRecord, error) {
			current.Entries = append(current.Entries, &Entry{Kind: "stmt", Source: "x := 1"})
			return &LogRecord{Input: "x := 1", Output: json.RawMessage(`{"ok":true}`)}, nil
		})
		Expect(err).To(HaveOccurred())
		Expect(os.Remove(logPath)).To(Succeed())

		reopened := NewStore(store.Dir)
		loaded, err := reopened.Load(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(BeEmpty())
		records, err := reopened.ReadLog(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(records).To(BeEmpty())
	})

	ginkgo.It("reports incomplete history in a legacy session before evaluating", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		data, err := json.Marshal(st)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(store.statePath(st.ID), data, 0o600)).To(Succeed())
		Expect(os.WriteFile(store.logPath(st.ID), []byte("{invalid"), 0o600)).To(Succeed())

		_, err = store.ReadLog(st.ID)
		Expect(err).To(MatchError(ContainSubstring("incomplete record")))
		err = store.WithLockAndLog(st.ID, func(*State) (*LogRecord, error) {
			ginkgo.Fail("evaluation started with invalid history")
			return nil, nil
		})
		Expect(err).To(MatchError(ContainSubstring("incomplete record")))
	})

	ginkgo.It("reports history cleanup failure after the session has ended", func() {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		logPath := store.logPath(st.ID)
		Expect(os.Mkdir(logPath, 0o700)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(logPath, "entry"), nil, 0o600)).To(Succeed())

		err = store.Delete(st.ID)
		Expect(err).To(MatchError(And(ContainSubstring("ended"), ContainSubstring(logPath))))
		_, err = store.Load(st.ID)
		Expect(err).To(MatchError(ContainSubstring("not found")))
		Expect(store.lockPath(st.ID)).To(BeAnExistingFile())
	})

	ginkgo.DescribeTable("recovers the committed state and history after an interrupted update", func(legacy bool) {
		st, err := store.Create("/proj")
		Expect(err).NotTo(HaveOccurred())
		logPath := filepath.Join(store.Dir, st.ID+".jsonl")
		first := &LogRecord{Input: "first", Output: json.RawMessage(`{"ok":true}`)}
		if legacy {
			data, err := json.Marshal(st)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(filepath.Join(store.Dir, st.ID+".json"), data, 0o600)).To(Succeed())
			logData, err := json.Marshal(first)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(logPath, append(logData, '\n'), 0o600)).To(Succeed())
		} else {
			Expect(store.AppendLog(st.ID, first)).To(Succeed())
		}

		stopWriterBeforeStateCommit(store.Dir, st.ID)
		raw, err := os.ReadFile(logPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(raw)).To(ContainSubstring(`"input":"interrupted"`))

		reopened := NewStore(store.Dir)
		loaded, err := reopened.Load(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(BeEmpty())
		records, err := reopened.ReadLog(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(records).To(HaveLen(1))
		Expect(string(records[0])).To(ContainSubstring(`"input":"first"`))

		Expect(reopened.WithLockAndLog(st.ID, func(current *State) (*LogRecord, error) {
			current.Entries = append(current.Entries, &Entry{Kind: "stmt", Source: "next"})
			return &LogRecord{Input: "next", Output: json.RawMessage(`{"ok":true}`)}, nil
		})).To(Succeed())
		records, err = reopened.ReadLog(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(records).To(HaveLen(2))
		Expect(string(records[1])).To(ContainSubstring(`"input":"next"`))
		raw, err = os.ReadFile(logPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(raw)).NotTo(ContainSubstring("interrupted"))
		loaded, err = reopened.Load(st.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Entries).To(HaveLen(1))
		Expect(loaded.Entries[0].Source).To(Equal("next"))
	},
		ginkgo.Entry("new sessions", false),
		ginkgo.Entry("legacy sessions", true),
	)

})

const (
	storeWorkerDir = "REPLAI_TEST_STORE_DIR"
	storeWorkerID  = "REPLAI_TEST_STORE_ID"
	storeReadyFile = "writer-appended"
)

func stopWriterBeforeStateCommit(dir, id string) {
	ginkgo.GinkgoHelper()
	binary, err := os.Executable()
	Expect(err).NotTo(HaveOccurred())
	writer := exec.Command(binary, "-test.run=^TestStoreInterruptedWriter$")
	writer.Env = append(os.Environ(), storeWorkerDir+"="+dir, storeWorkerID+"="+id)
	writer.Stderr = ginkgo.GinkgoWriter
	stdin, err := writer.StdinPipe()
	Expect(err).NotTo(HaveOccurred())
	defer stdin.Close()
	Expect(writer.Start()).To(Succeed())
	defer func() {
		_ = writer.Process.Kill()
		_ = writer.Wait()
	}()
	Eventually(func() error {
		_, err := os.Stat(filepath.Join(dir, storeReadyFile))
		return err
	}).WithTimeout(10 * time.Second).Should(Succeed())

	Expect(writer.Process.Kill()).To(Succeed())
	var exitErr *exec.ExitError
	Expect(writer.Wait()).To(BeAssignableToTypeOf(exitErr))
	Expect(writer.ProcessState.Sys().(syscall.WaitStatus).Signaled()).To(BeTrue())
}

// TestStoreInterruptedWriter is a subprocess fixture for the Ginkgo recovery
// spec. It holds the real store lock until the parent kills it after append.
func TestStoreInterruptedWriter(t *testing.T) {
	dir := os.Getenv(storeWorkerDir)
	if dir == "" {
		return
	}
	id := os.Getenv(storeWorkerID)
	store := NewStore(dir)
	err := store.withSession(id, func(saved *storedSession) error {
		if err := store.sealHistory(saved); err != nil {
			return err
		}
		saved.Entries = append(saved.Entries, &Entry{Kind: "stmt", Source: "interrupted"})
		record := &LogRecord{Input: "interrupted", Output: json.RawMessage(`{"ok":true}`)}
		if _, err := store.appendLog(id, *saved.LogBytes, record); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, storeReadyFile), nil, 0o600); err != nil {
			return err
		}
		_, err := io.Copy(io.Discard, os.Stdin)
		return err
	})
	t.Fatalf("writer exited before interruption: %v", err)
}

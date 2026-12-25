package downloader

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/anacrolix/torrent"
	"golang.org/x/sys/windows"
)

var getProcessHandleCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")

func processHandleCount(b *testing.B) uint32 {
	b.Helper()
	var count uint32
	ok, _, err := getProcessHandleCount.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		b.Fatal(err)
	}
	return count
}

func BenchmarkBTMultiFileLoopback(b *testing.B) {
	const fileCount, fileSize = 120, 128 << 10
	for _, concurrent := range []int{1, 3} {
		b.Run(fmt.Sprintf("%dTasks", concurrent), func(b *testing.B) {
			b.StopTimer()
			fixtures := make([]*fixture, concurrent)
			mux := http.NewServeMux()
			for i := range fixtures {
				random := rand.New(rand.NewPCG(uint64(i), 0))
				files := make(map[string][]byte, fileCount)
				for j := range fileCount {
					data := make([]byte, fileSize)
					for k := range data {
						data[k] = byte(random.Uint32())
					}
					files[fmt.Sprintf("release/file-%03d.mkv", j)] = data
				}
				f := newTransferFixture(b, files, 0)
				fixtures[i] = f
				mux.HandleFunc(fmt.Sprintf("/%d", i), func(w http.ResponseWriter, _ *http.Request) {
					if err := f.mi.Write(w); err != nil {
						b.Error(err)
					}
				})
			}
			server := httptest.NewServer(mux)
			defer server.Close()
			root := b.TempDir()
			b.SetBytes(int64(concurrent * fileCount * fileSize))
			var peak, peakDelta, payloadPeak uint32
			for run := range b.N {
				dir := filepath.Join(root, fmt.Sprint(run))
				e := testEngine(b, Config{DataDir: filepath.Join(dir, "state"), DownloadLimit: concurrent})
				active := make([]*torrent.Torrent, concurrent)
				stores := make([]*diskTorrent, concurrent)
				tasks := make([]Task, concurrent)
				for i := range fixtures {
					task := Task{
						ID: fmt.Sprint(i), TorrentURL: fmt.Sprintf("%s/%d", server.URL, i),
						Folder: filepath.Join(dir, fmt.Sprintf("content-%d", i)),
					}
					if err := e.Ensure(task); err != nil {
						b.Fatal(err)
					}
					tasks[i] = task
					e.mu.Lock()
					active[i], stores[i] = e.tasks[task.ID].torrent, e.tasks[task.ID].storage.torrent()
					e.mu.Unlock()
				}
				base := processHandleCount(b)
				start := time.Now()
				b.StartTimer()
				for i, t := range active {
					t.AddPeers([]torrent.PeerInfo{{Addr: fixtures[i].seed.ListenAddrs()[0], Trusted: true}})
				}
				for {
					count := processHandleCount(b)
					peak = max(peak, count)
					peakDelta = max(peakDelta, count-min(base, count))
					complete, handles := true, 0
					for i, t := range active {
						complete = complete && t.Complete().Bool()
						handles += stores[i].openHandleCount()
					}
					payloadPeak = max(payloadPeak, uint32(handles))
					if complete {
						break
					}
					if time.Since(start) > 30*time.Second {
						b.Fatalf("loopback transfer stalled: %+v", e.Snapshot())
					}
					time.Sleep(2 * time.Millisecond)
				}
				b.StopTimer()
				for i, task := range tasks {
					if err := e.Pause(task.ID); err != nil {
						b.Fatal(err)
					}
					if n := stores[i].openHandleCount(); n != 0 {
						b.Fatalf("pause left %d payload handles", n)
					}
					if err := os.Rename(task.Folder, task.Folder+"-moved"); err != nil {
						b.Fatal(err)
					}
				}
				if err := e.Close(); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(peak), "process-handles-peak")
			b.ReportMetric(float64(peakDelta), "process-handles-peak-delta")
			b.ReportMetric(float64(payloadPeak), "payload-handles-peak")
		})
	}
}

package downloader

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

func setupBenchTorrent(b *testing.B, siblingCount int, fileCount int, fileSize int64, pieceLen int64) (storage.TorrentImpl, *diskTorrent, *metainfo.Info) {
	b.Helper()
	dir, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	// Populate sibling files in the same directory to reflect a shared anime/fansub folder.
	for i := range siblingCount {
		name := filepath.Join(dir, fmt.Sprintf("sibling-%03d.mkv", i))
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	info := &metainfo.Info{
		Name:        "season-pack",
		PieceLength: pieceLen,
	}
	if fileCount == 1 {
		info.Name = "episode-01.mkv"
		info.Length = fileSize
	} else {
		info.Files = make([]metainfo.FileInfo, fileCount)
		for i := range fileCount {
			info.Files[i] = metainfo.FileInfo{
				Path:   []string{fmt.Sprintf("ep-%03d.mkv", i)},
				Length: fileSize,
			}
		}
	}
	totalLen := info.TotalLength()
	numPieces := int((totalLen + pieceLen - 1) / pieceLen)
	info.Pieces = make([]byte, numPieces*20)
	var failure atomic.Pointer[taskFailure]
	store := &diskStorage{
		folder:     dir,
		completion: storage.NewMapPieceCompletion(),
		failure:    &failure,
	}
	impl, err := store.OpenTorrent(context.Background(), info, metainfo.Hash{1, 2, 3})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := impl.Close(); err != nil {
			b.Error(err)
		}
	})
	return impl, store.torrent(), info
}

func BenchmarkDiskPieceWrite16KiBLargeDir(b *testing.B) {
	const (
		chunkSize = 16 << 10
		pieceLen  = 256 << 10
		totalSize = 4 << 20 // 4 MiB = 256 x 16 KiB chunks
	)
	impl, dt, info := setupBenchTorrent(b, 120, 1, totalSize, pieceLen)
	var opens atomic.Int64
	dt.onOpenPayload = func(string, int) { opens.Add(1) }
	chunk := make([]byte, chunkSize)
	for i := range chunk {
		chunk[i] = byte(i)
	}
	numPieces := info.NumPieces()

	b.SetBytes(totalSize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for pi := range numPieces {
			pInfo := info.Piece(pi)
			piece := impl.Piece(pInfo)
			for off := int64(0); off < pInfo.Length(); off += chunkSize {
				n := min(int64(chunkSize), pInfo.Length()-off)
				if _, err := piece.WriteAt(chunk[:n], off); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(opens.Load())/float64(b.N), "opens/op")
}

func BenchmarkDiskPieceRead16KiBLargeDir(b *testing.B) {
	const (
		chunkSize = 16 << 10
		pieceLen  = 256 << 10
		totalSize = 4 << 20
	)
	impl, dt, info := setupBenchTorrent(b, 120, 1, totalSize, pieceLen)
	chunk := make([]byte, chunkSize)
	numPieces := info.NumPieces()
	// Pre-populate file content so ReadAt reads full bytes.
	for pi := range numPieces {
		pInfo := info.Piece(pi)
		piece := impl.Piece(pInfo)
		for off := int64(0); off < pInfo.Length(); off += chunkSize {
			n := min(int64(chunkSize), pInfo.Length()-off)
			if _, err := piece.WriteAt(chunk[:n], off); err != nil {
				b.Fatal(err)
			}
		}
	}
	if err := dt.releaseFiles(); err != nil {
		b.Fatal(err)
	}
	var opens atomic.Int64
	dt.onOpenPayload = func(string, int) { opens.Add(1) }

	b.SetBytes(totalSize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for pi := range numPieces {
			pInfo := info.Piece(pi)
			piece := impl.Piece(pInfo)
			for off := int64(0); off < pInfo.Length(); off += chunkSize {
				n := min(int64(chunkSize), pInfo.Length()-off)
				if _, err := piece.ReadAt(chunk[:n], off); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(opens.Load())/float64(b.N), "opens/op")
}

func BenchmarkDiskPieceWrite16KiBMultiFile120(b *testing.B) {
	const (
		chunkSize = 16 << 10
		pieceLen  = 256 << 10
		fileCount = 120
		fileSize  = 32 << 10 // 120 x 32 KiB = 3.75 MiB
	)
	impl, dt, info := setupBenchTorrent(b, 0, fileCount, fileSize, pieceLen)
	var opens atomic.Int64
	dt.onOpenPayload = func(string, int) { opens.Add(1) }
	chunk := make([]byte, chunkSize)
	numPieces := info.NumPieces()

	b.SetBytes(fileCount * fileSize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for pi := range numPieces {
			pInfo := info.Piece(pi)
			piece := impl.Piece(pInfo)
			for off := int64(0); off < pInfo.Length(); off += chunkSize {
				n := min(int64(chunkSize), pInfo.Length()-off)
				if _, err := piece.WriteAt(chunk[:n], off); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(opens.Load())/float64(b.N), "opens/op")
}

func BenchmarkDiskPieceMarkCompleteLargeDir(b *testing.B) {
	const (
		chunkSize = 16 << 10
		pieceLen  = 256 << 10
		totalSize = 4 << 20
	)
	impl, dt, info := setupBenchTorrent(b, 120, 1, totalSize, pieceLen)
	chunk := make([]byte, chunkSize)
	numPieces := info.NumPieces()

	b.Run("WriteAndMarkComplete", func(b *testing.B) {
		var opens atomic.Int64
		dt.onOpenPayload = func(string, int) { opens.Add(1) }
		b.SetBytes(pieceLen)
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			pInfo := info.Piece(i % numPieces)
			piece := impl.Piece(pInfo)
			for off := int64(0); off < pInfo.Length(); off += chunkSize {
				n := min(int64(chunkSize), pInfo.Length()-off)
				if _, err := piece.WriteAt(chunk[:n], off); err != nil {
					b.Fatal(err)
				}
			}
			if err := piece.MarkComplete(); err != nil {
				b.Fatal(err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(opens.Load())/float64(b.N), "opens/op")
	})

	b.Run("ReverifyMarkCompleteOnly", func(b *testing.B) {
		// Pre-populate file content once.
		for pi := range numPieces {
			pInfo := info.Piece(pi)
			piece := impl.Piece(pInfo)
			for off := int64(0); off < pInfo.Length(); off += chunkSize {
				n := min(int64(chunkSize), pInfo.Length()-off)
				if _, err := piece.WriteAt(chunk[:n], off); err != nil {
					b.Fatal(err)
				}
			}
		}
		var opens atomic.Int64
		dt.onOpenPayload = func(string, int) { opens.Add(1) }
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			pInfo := info.Piece(i % numPieces)
			if err := impl.Piece(pInfo).MarkComplete(); err != nil {
				b.Fatal(err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(opens.Load())/float64(b.N), "opens/op")
	})
}

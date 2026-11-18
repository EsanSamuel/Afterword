package services

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	ffmpeg_go "github.com/u2takey/ffmpeg-go"
)

type AudioResult struct {
	ID         string
	Data       []byte
	SampleRate int
	Channels   int
	Duration   time.Duration
	Path       string
}

type AudioService interface {
	ExtractAudio(ctx context.Context, input string) (*AudioResult, error)
}

type audioService struct {
	baseTempDir string
	timeout     time.Duration
}

type AudioChunk struct {
	MeetingID string        `json:"meeting_id"`
	Index     int           `json:"index"`
	FilePath  string        `json:"file_path"`
	StartTime time.Duration `json:"start_time"`
	EndTime   time.Duration `json:"end_time"`
}

type AudioChunker struct {
	meetingID     string
	outputDir     string
	sampleRate    int
	channels      int
	bitsPerSample int
	chunkDuration time.Duration

	chunkSize int
	buffer    []byte
	nextIndex int
	closed    bool
}

func NewAudioService(baseTempDir string, timeout time.Duration) AudioService {
	if baseTempDir == "" {
		baseTempDir = os.TempDir()
	}
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	return &audioService{baseTempDir: baseTempDir, timeout: timeout}
}

func (s *audioService) ExtractAudio(ctx context.Context, input string) (*AudioResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	if _, err := os.Stat(input); err != nil {
		return nil, fmt.Errorf("input file not accessible: %w", err)
	}

	id := uuid.NewString()

	audioDir := "audio"
	if err := os.MkdirAll(audioDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create audio directory: %w", err)
	}

	audioPath := filepath.Join(audioDir, id+".wav")
	var stderr bytes.Buffer
	cmd := ffmpeg_go.Input(input).
		Output(audioPath, ffmpeg_go.KwArgs{
			"vn": "",    // disable video
			"ac": 1,     // mono
			"ar": 16000, // 16 kHz, tuned for downstream STT
		}).
		WithErrorOutput(&stderr)

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg extraction failed: %w: %s", err, stderr.String())
	}

	durationSeconds := probeAudioDuration(audioPath)
	if durationSeconds <= 0 {
		return nil, fmt.Errorf("failed to determine audio length")
	}
	duration := time.Duration(durationSeconds * float64(time.Second))

	return &AudioResult{
		ID:         id,
		Data:       nil, // avoid keeping whole audio in heap RAM
		SampleRate: 16000,
		Channels:   1,
		Duration:   duration,
		Path:       audioPath,
	}, nil
}

func wavDuration(data []byte) (time.Duration, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, fmt.Errorf("invalid WAV data")
	}

	var sampleRate, byteRate uint32
	var dataSize uint32
	for offset := 12; offset+8 <= len(data); {
		chunkSize := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		chunkEnd := offset + 8 + chunkSize
		if chunkEnd > len(data) {
			return 0, fmt.Errorf("truncated WAV chunk")
		}
		switch string(data[offset : offset+4]) {
		case "fmt ":
			if chunkSize < 12 {
				return 0, fmt.Errorf("invalid WAV format chunk")
			}
			sampleRate = binary.LittleEndian.Uint32(data[offset+12 : offset+16])
			byteRate = binary.LittleEndian.Uint32(data[offset+16 : offset+20])
		case "data":
			dataSize = uint32(chunkSize)
		}
		offset = chunkEnd
		if chunkSize%2 != 0 {
			offset++
		}
	}
	if sampleRate == 0 || byteRate == 0 {
		return 0, fmt.Errorf("missing WAV format information")
	}
	return time.Duration((uint64(dataSize) * uint64(time.Second)) / uint64(byteRate)), nil
}

// SplitWAVFile splits PCM WAV into overlapping files without loading the complete
// recording into memory. Chunk timestamps are offsets into the source.
func SplitWAVFile(inputPath, meetingID, outputDir string, chunkDuration, overlap time.Duration) ([]AudioChunk, error) {
	if chunkDuration <= 0 || overlap < 0 || overlap >= chunkDuration {
		return nil, fmt.Errorf("invalid chunk duration or overlap")
	}
	f, err := os.Open(inputPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var riff [12]byte
	if _, err := io.ReadFull(f, riff[:]); err != nil {
		return nil, fmt.Errorf("reading WAV header: %w", err)
	}
	if string(riff[:4]) != "RIFF" || string(riff[8:]) != "WAVE" {
		return nil, fmt.Errorf("input is not a RIFF WAV")
	}
	var sampleRate, byteRate uint32
	var channels, bitsPerSample, blockAlign uint16
	var dataOffset int64
	var dataSize uint32
	foundFmt, foundData := false, false
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(f, hdr[:]); err != nil {
			return nil, fmt.Errorf("WAV is missing fmt or data chunk: %w", err)
		}
		size := binary.LittleEndian.Uint32(hdr[4:])
		switch string(hdr[:4]) {
		case "fmt ":
			if size < 16 {
				return nil, fmt.Errorf("invalid WAV fmt chunk")
			}
			var fmtData [16]byte
			if _, err := io.ReadFull(f, fmtData[:]); err != nil {
				return nil, err
			}
			if binary.LittleEndian.Uint16(fmtData[:2]) != 1 {
				return nil, fmt.Errorf("only PCM WAV input is supported")
			}
			channels = binary.LittleEndian.Uint16(fmtData[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtData[4:8])
			byteRate = binary.LittleEndian.Uint32(fmtData[8:12])
			blockAlign = binary.LittleEndian.Uint16(fmtData[12:14])
			bitsPerSample = binary.LittleEndian.Uint16(fmtData[14:16])
			foundFmt = true
			if _, err := f.Seek(int64(size)-16, io.SeekCurrent); err != nil {
				return nil, err
			}
		case "data":
			dataOffset, _ = f.Seek(0, io.SeekCurrent)
			dataSize = size
			foundData = true
			if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
				return nil, err
			}
		default:
			if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
				return nil, err
			}
		}
		if size%2 != 0 {
			if _, err := f.Seek(1, io.SeekCurrent); err != nil {
				return nil, err
			}
		}
		if foundFmt && foundData {
			break
		}
	}
	if sampleRate == 0 || channels == 0 || blockAlign == 0 || byteRate == 0 || bitsPerSample == 0 {
		return nil, fmt.Errorf("invalid WAV format")
	}
	if uint32(blockAlign) != uint32(channels)*uint32(bitsPerSample)/8 || byteRate != sampleRate*uint32(blockAlign) {
		return nil, fmt.Errorf("inconsistent WAV format rates")
	}
	if dataSize%uint32(blockAlign) != 0 {
		return nil, fmt.Errorf("WAV data ends in a partial audio frame")
	}
	chunkFrames := int64(chunkDuration) * int64(sampleRate) / int64(time.Second)
	overlapFrames := int64(overlap) * int64(sampleRate) / int64(time.Second)
	stepFrames := chunkFrames - overlapFrames
	if chunkFrames <= 0 || stepFrames <= 0 {
		return nil, fmt.Errorf("chunk duration is too small for this sample rate")
	}
	totalFrames := int64(dataSize) / int64(blockAlign)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return nil, err
	}
	chunks := make([]AudioChunk, 0, (totalFrames+stepFrames-1)/stepFrames)
	complete := false
	defer func() {
		if !complete {
			for _, chunk := range chunks {
				_ = os.Remove(chunk.FilePath)
			}
		}
	}()
	for index, start := 0, int64(0); start < totalFrames; index, start = index+1, start+stepFrames {
		frames := chunkFrames
		if remaining := totalFrames - start; frames > remaining {
			frames = remaining
		}
		pcm := make([]byte, frames*int64(blockAlign))
		if _, err := f.Seek(dataOffset+start*int64(blockAlign), io.SeekStart); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(f, pcm); err != nil {
			return nil, fmt.Errorf("reading WAV chunk %d: %w", index, err)
		}
		filePath := filepath.Join(outputDir, fmt.Sprintf("%s_chunk_%04d.wav", meetingID, index))
		if err := writeWAV(filePath, pcm, int(sampleRate), int(channels), int(bitsPerSample)); err != nil {
			_ = os.Remove(filePath)
			return nil, fmt.Errorf("writing WAV chunk %d: %w", index, err)
		}
		startTime := time.Duration(start) * time.Second / time.Duration(sampleRate)
		endTime := time.Duration(start+frames) * time.Second / time.Duration(sampleRate)
		chunks = append(chunks, AudioChunk{MeetingID: meetingID, Index: index, FilePath: filePath, StartTime: startTime, EndTime: endTime})
	}
	complete = true
	return chunks, nil
}

// NewAudioChunker creates a chunker for PCM audio.
func NewAudioChunker(
	meetingID string,
	outputDir string,
	sampleRate int,
	channels int,
	bitsPerSample int,
	chunkDuration time.Duration,
) (*AudioChunker, error) {

	if sampleRate <= 0 || channels <= 0 || bitsPerSample <= 0 ||
		bitsPerSample%8 != 0 || chunkDuration <= 0 {
		return nil, fmt.Errorf("invalid audio configuration")
	}

	blockAlign := channels * (bitsPerSample / 8)
	bytesPerSecond := sampleRate * blockAlign

	chunkSize := int(
		time.Duration(bytesPerSecond) * chunkDuration / time.Second,
	)

	// WAV chunks must end on complete audio frames.
	chunkSize -= chunkSize % blockAlign

	if chunkSize <= 0 {
		return nil, fmt.Errorf("chunk size too small")
	}

	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return nil, err
	}

	return &AudioChunker{
		meetingID:     meetingID,
		outputDir:     outputDir,
		sampleRate:    sampleRate,
		channels:      channels,
		bitsPerSample: bitsPerSample,
		chunkDuration: chunkDuration,
		chunkSize:     chunkSize,
		buffer:        make([]byte, 0, chunkSize),
	}, nil
}

// WritePCM receives incoming PCM audio.
// It returns any chunks that have become ready for processing.
func (c *AudioChunker) WritePCM(data []byte) ([]AudioChunk, error) {
	if c.closed {
		return nil, fmt.Errorf("chunker is already closed")
	}

	c.buffer = append(c.buffer, data...)

	var ready []AudioChunk

	for len(c.buffer) >= c.chunkSize {
		pcm := append([]byte(nil), c.buffer[:c.chunkSize]...)
		c.buffer = c.buffer[c.chunkSize:]

		chunk, err := c.saveChunk(pcm)
		if err != nil {
			return ready, err
		}

		ready = append(ready, chunk)
	}

	return ready, nil
}

// Finalize flushes the remaining audio when the meeting ends.
func (c *AudioChunker) Finalize() ([]AudioChunk, error) {
	if c.closed {
		return nil, nil
	}

	c.closed = true

	if len(c.buffer) == 0 {
		return nil, nil
	}

	blockAlign := c.channels * (c.bitsPerSample / 8)

	if len(c.buffer)%blockAlign != 0 {
		return nil, fmt.Errorf("incomplete PCM audio frame")
	}

	pcm := append([]byte(nil), c.buffer...)
	c.buffer = nil

	chunk, err := c.saveChunk(pcm)
	if err != nil {
		return nil, err
	}

	return []AudioChunk{chunk}, nil
}

func (c *AudioChunker) saveChunk(pcm []byte) (AudioChunk, error) {
	index := c.nextIndex

	filename := fmt.Sprintf(
		"%s_chunk_%04d.wav",
		c.meetingID,
		index,
	)

	finalPath := filepath.Join(c.outputDir, filename)

	if err := writeWAV(
		finalPath,
		pcm,
		c.sampleRate,
		c.channels,
		c.bitsPerSample,
	); err != nil {
		return AudioChunk{}, err
	}

	bytesPerSecond := c.sampleRate *
		c.channels *
		(c.bitsPerSample / 8)

	start := time.Duration(index) * c.chunkDuration
	duration := time.Duration(len(pcm)) *
		time.Second / time.Duration(bytesPerSecond)

	c.nextIndex++

	return AudioChunk{
		MeetingID: c.meetingID,
		Index:     index,
		FilePath:  finalPath,
		StartTime: start,
		EndTime:   start + duration,
	}, nil
}

// writeWAV writes a standard PCM WAV file.
func writeWAV(
	path string,
	pcm []byte,
	sampleRate int,
	channels int,
	bitsPerSample int,
) error {

	blockAlign := channels * (bitsPerSample / 8)
	byteRate := sampleRate * blockAlign

	header := make([]byte, 44)

	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(
		header[4:8], uint32(36+len(pcm)),
	)
	copy(header[8:12], "WAVE")

	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1)
	binary.LittleEndian.PutUint16(
		header[22:24], uint16(channels),
	)
	binary.LittleEndian.PutUint32(
		header[24:28], uint32(sampleRate),
	)
	binary.LittleEndian.PutUint32(
		header[28:32], uint32(byteRate),
	)
	binary.LittleEndian.PutUint16(
		header[32:34], uint16(blockAlign),
	)
	binary.LittleEndian.PutUint16(
		header[34:36], uint16(bitsPerSample),
	)

	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(
		header[40:44], uint32(len(pcm)),
	)

	file, err := os.Create(path)
	if err != nil {
		return err
	}

	_, writeErr := file.Write(header)
	if writeErr == nil {
		_, writeErr = file.Write(pcm)
	}

	closeErr := file.Close()

	if writeErr != nil {
		return writeErr
	}

	return closeErr
}

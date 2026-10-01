import sys
import json
import os

def transcribe(audio_path, model_name="base"):
    try:
        from faster_whisper import WhisperModel
        model = WhisperModel(model_name, device="cpu", compute_type="int8")
        segments, info = model.transcribe(audio_path, beam_size=5)
        transcription = []
        for segment in segments:
            from_ms = int(segment.start * 1000)
            to_ms = int(segment.end * 1000)
            transcription.append({
                "timestamps": {
                    "from": f"{int(segment.start // 60):02d}:{int(segment.start % 60):02d}",
                    "to": f"{int(segment.end // 60):02d}:{int(segment.end % 60):02d}"
                },
                "offsets": {
                    "from": from_ms,
                    "to": to_ms
                },
                "text": segment.text.strip()
            })
        
        result = {
            "result": {"language": info.language},
            "transcription": transcription
        }
        print(json.dumps(result))
        return
    except ImportError:
        pass

    try:
        import whisper
        model = whisper.load_model(model_name)
        res = model.transcribe(audio_path)
        transcription = []
        for segment in res.get("segments", []):
            from_ms = int(segment["start"] * 1000)
            to_ms = int(segment["end"] * 1000)
            transcription.append({
                "timestamps": {
                    "from": f"{int(segment['start'] // 60):02d}:{int(segment['start'] % 60):02d}",
                    "to": f"{int(segment['end'] // 60):02d}:{int(segment['end'] % 60):02d}"
                },
                "offsets": {
                    "from": from_ms,
                    "to": to_ms
                },
                "text": segment["text"].strip()
            })
        
        result = {
            "result": {"language": res.get("language", "en")},
            "transcription": transcription
        }
        print(json.dumps(result))
        return
    except ImportError:
        sys.stderr.write("Neither faster-whisper nor openai-whisper is installed in python environment.\n")
        sys.exit(1)

if __name__ == "__main__":
    if len(sys.argv) < 2:
        sys.stderr.write("Usage: python transcribe.py <audio_path> [model_name]\n")
        sys.exit(1)
    audio_path = sys.argv[1]
    model = sys.argv[2] if len(sys.argv) > 2 else "base"
    transcribe(audio_path, model)

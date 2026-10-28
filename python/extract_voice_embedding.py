
import argparse
import json
from pathlib import Path

import soundfile as sf
import torch
import torchaudio

from speechbrain.inference.speaker import EncoderClassifier
from speechbrain.utils.fetching import LocalStrategy


MODEL_NAME = "speechbrain/spkrec-ecapa-voxceleb"

PROJECT_ROOT = Path(__file__).resolve().parent.parent
MODEL_DIR = PROJECT_ROOT / "models" / "spkrec-ecapa-voxceleb"


def parse_arguments():
    parser = argparse.ArgumentParser(
        description="Extract a speaker voice embedding from a WAV file."
    )

    parser.add_argument(
        "audio_path",
        help="Path to the speaker's WAV audio file.",
    )

    parser.add_argument(
        "output_path",
        help="Path where the embedding JSON file will be saved.",
    )

    return parser.parse_args()


def load_audio(audio_path: Path):
    """Load audio, convert it to mono, and resample it to 16 kHz."""

    audio, sample_rate = sf.read(
        str(audio_path),
        dtype="float32",
        always_2d=True,
    )

    if audio.size == 0:
        raise ValueError(f"Audio file is empty: {audio_path}")

    # SoundFile returns (samples, channels).
    # PyTorch expects (channels, samples).
    signal = torch.from_numpy(audio.T.copy())

    # Convert stereo or multichannel audio to mono.
    if signal.shape[0] > 1:
        signal = signal.mean(dim=0, keepdim=True)

    # SpeechBrain's speaker model expects 16 kHz audio.
    if sample_rate != 16000:
        signal = torchaudio.functional.resample(
            signal,
            orig_freq=sample_rate,
            new_freq=16000,
        )
        sample_rate = 16000

    duration = signal.shape[1] / sample_rate

    if duration < 1:
        print(
            f"Warning: audio is only {duration:.2f} seconds. "
            "The embedding may be unreliable."
        )

    return signal, sample_rate, duration


def load_model():
    """Load the pretrained ECAPA-TDNN speaker embedding model."""

    print("Loading SpeechBrain model...")

    return EncoderClassifier.from_hparams(
        source=MODEL_NAME,
        savedir=str(MODEL_DIR),
        run_opts={"device": "cpu"},
        local_strategy=LocalStrategy.COPY,
    )


def extract_embedding(classifier, signal):
    """Generate a speaker embedding from the audio tensor."""

    print("Extracting voice embedding...")

    with torch.no_grad():
        embedding = classifier.encode_batch(signal)

    embedding = embedding.squeeze().cpu().float()

    if embedding.ndim != 1:
        raise ValueError(
            f"Unexpected embedding shape: {tuple(embedding.shape)}"
        )

    embedding_values = embedding.tolist()

    if not all(torch.isfinite(embedding).tolist()):
        raise ValueError("Embedding contains invalid numeric values.")

    return embedding_values


def save_embedding(
    output_path: Path,
    embedding_values: list[float],
):
    """Save the embedding in JSON format for the Go backend."""

    output_path.parent.mkdir(parents=True, exist_ok=True)

    data = {
        "model": MODEL_NAME,
        "dimensions": len(embedding_values),
        "embedding": embedding_values,
    }

    with output_path.open("w", encoding="utf-8") as file:
        json.dump(data, file, indent=2, allow_nan=False)

    print(f"Embedding dimensions: {len(embedding_values)}")
    print(f"Embedding saved to: {output_path}")


def main():
    args = parse_arguments()

    audio_path = Path(args.audio_path).resolve()
    output_path = Path(args.output_path).resolve()

    if not audio_path.is_file():
        raise FileNotFoundError(
            f"Audio file not found: {audio_path}"
        )

    print(f"Input audio: {audio_path}")

    signal, sample_rate, duration = load_audio(audio_path)

    print(f"Sample rate: {sample_rate} Hz")
    print(f"Duration: {duration:.2f} seconds")

    classifier = load_model()

    embedding_values = extract_embedding(classifier, signal)

    save_embedding(output_path, embedding_values)

    print("Voice embedding extraction completed successfully.")


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        raise SystemExit(f"Voice embedding error: {exc}") from exc

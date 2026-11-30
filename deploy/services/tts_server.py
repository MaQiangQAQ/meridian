import io
import os
import time
import asyncio
import logging
from typing import Optional

import numpy as np
import soundfile as sf
import torch
import uvicorn
from fastapi import FastAPI, HTTPException
from fastapi.responses import Response
from pydantic import BaseModel
from qwen_tts import Qwen3TTSModel

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("qwen3-tts")

MODEL_PATH = os.environ.get("MODEL_PATH", "/srv/meridian/models/demo-tts-model")
SERVED_MODEL_NAME = os.environ.get("SERVED_MODEL_NAME", "demo-tts")
HOST = os.environ.get("HOST", "127.0.0.1")
PORT = int(os.environ.get("PORT", "18007"))

app = FastAPI(title="Meridian Qwen3-TTS OpenAI-Compatible Server")
model: Optional[Qwen3TTSModel] = None
speakers: list[str] = []
infer_lock = asyncio.Lock()

OPENAI_VOICE_MAP = {
    "coral": "Vivian",
    "alloy": "Serena",
    "echo": "Ryan",
    "fable": "Aiden",
    "onyx": "Uncle_Fu",
    "nova": "Sohee",
    "shimmer": "Ono_Anna",
}


class SpeechRequest(BaseModel):
    model: Optional[str] = None
    input: str
    voice: Optional[str] = "Vivian"
    response_format: Optional[str] = "wav"
    speed: Optional[float] = 1.0
    instructions: Optional[str] = None
    language: Optional[str] = "Auto"


@app.on_event("startup")
def load_model():
    global model, speakers
    t0 = time.time()
    log.info("Loading Qwen3-TTS from %s ...", MODEL_PATH)
    model = Qwen3TTSModel.from_pretrained(
        MODEL_PATH,
        device_map="cuda:0",
        dtype=torch.bfloat16,
    )
    try:
        speakers = list(model.get_supported_speakers() or [])
    except Exception:
        speakers = ["Vivian", "Serena", "Uncle_Fu", "Dylan", "Eric", "Ryan", "Aiden", "Ono_Anna", "Sohee"]
    log.info("Loaded Qwen3-TTS in %.1fs; speakers=%s", time.time() - t0, speakers)


@app.get("/health")
def health():
    if model is None:
        raise HTTPException(status_code=503, detail="model loading")
    return {"status": "ok", "model": SERVED_MODEL_NAME, "voices": len(speakers)}


@app.get("/v1/models")
def list_models():
    return {
        "object": "list",
        "data": [{
            "id": SERVED_MODEL_NAME,
            "object": "model",
            "created": int(time.time()),
            "owned_by": "meridian-tts",
        }],
    }


@app.get("/v1/audio/voices")
def list_voices():
    return {"voices": speakers, "model": SERVED_MODEL_NAME}


def _resolve_speaker(voice: Optional[str]) -> str:
    if not voice:
        return speakers[0] if speakers else "Vivian"
    v = voice.strip()
    if v in speakers:
        return v
    low = v.lower()
    for s in speakers:
        if s.lower() == low:
            return s
    mapped = OPENAI_VOICE_MAP.get(low)
    if mapped and mapped in speakers:
        return mapped
    return speakers[0] if speakers else "Vivian"


def _encode_audio(wav: np.ndarray, sr: int, fmt: str) -> tuple[bytes, str]:
    fmt = (fmt or "wav").lower()
    buf = io.BytesIO()
    if fmt == "pcm":
        pcm16 = (np.clip(wav, -1.0, 1.0) * 32767.0).astype(np.int16)
        return pcm16.tobytes(), "audio/pcm"
    if fmt in ("ogg", "opus"):
        sf.write(buf, wav, sr, format="OGG", subtype="VORBIS")
        return buf.getvalue(), "audio/ogg"
    if fmt == "flac":
        sf.write(buf, wav, sr, format="FLAC")
        return buf.getvalue(), "audio/flac"
    if fmt == "mp3":
        try:
            import av
            container = av.open(buf, mode="w", format="mp3")
            stream = container.add_stream("mp3", rate=sr)
            pcm_f32 = np.asarray(wav, dtype=np.float32).reshape(1, -1)
            frame = av.AudioFrame.from_ndarray(pcm_f32, format="fltp", layout="mono")
            frame.sample_rate = sr
            for pkt in stream.encode(frame):
                container.mux(pkt)
            for pkt in stream.encode(None):
                container.mux(pkt)
            container.close()
            return buf.getvalue(), "audio/mpeg"
        except Exception as e:
            log.warning("mp3 encode failed (%s), falling back to wav", e)
            buf = io.BytesIO()
    sf.write(buf, wav, sr, format="WAV", subtype="PCM_16")
    return buf.getvalue(), "audio/wav"


@app.post("/v1/audio/speech")
async def create_speech(req: SpeechRequest):
    if model is None:
        raise HTTPException(status_code=503, detail="model loading")
    text = (req.input or "").strip()
    if not text:
        raise HTTPException(status_code=400, detail="input text is empty")
    speaker = _resolve_speaker(req.voice)
    instruct = (req.instructions or "").strip()
    lang = req.language or "Auto"

    async with infer_lock:
        def _run():
            kwargs = {"text": text, "language": lang, "speaker": speaker}
            if instruct:
                kwargs["instruct"] = instruct
            wavs, sr = model.generate_custom_voice(**kwargs)
            return np.asarray(wavs[0], dtype=np.float32), int(sr)
        wav, sr = await asyncio.to_thread(_run)

    data, media_type = _encode_audio(wav, sr, req.response_format or "wav")
    return Response(content=data, media_type=media_type)


if __name__ == "__main__":
    uvicorn.run(app, host=HOST, port=PORT, log_level="info")

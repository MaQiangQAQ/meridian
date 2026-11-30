import asyncio
import base64
import json
import logging
import os
import time
import uuid
from typing import Any, Optional

import numpy as np
import torch
import uvicorn
from fastapi import FastAPI, HTTPException, WebSocket, WebSocketDisconnect
from transformers import Qwen2_5OmniForConditionalGeneration, Qwen2_5OmniProcessor

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("qwen25-omni-realtime")

MODEL_PATH = os.environ.get("MODEL_PATH", "/srv/meridian/models/demo-realtime-model")
SERVED_MODEL_NAME = os.environ.get("SERVED_MODEL_NAME", "demo-realtime")
HOST = os.environ.get("HOST", "127.0.0.1")
PORT = int(os.environ.get("PORT", "18008"))
DEFAULT_SPEAKER = os.environ.get("OMNI_SPEAKER", "Chelsie")

QWEN_OMNI_SYSTEM = (
    "You are Qwen, a virtual human developed by the Qwen Team, Alibaba Group, "
    "capable of perceiving auditory and visual inputs, as well as generating text and speech."
)

app = FastAPI(title="Meridian demo-realtime-model OpenAI Realtime Server")
model: Optional[Qwen2_5OmniForConditionalGeneration] = None
processor: Optional[Qwen2_5OmniProcessor] = None
infer_lock = asyncio.Lock()


@app.on_event("startup")
def load_model():
    global model, processor
    t0 = time.time()
    log.info("Loading demo-realtime-model from %s ...", MODEL_PATH)
    processor = Qwen2_5OmniProcessor.from_pretrained(MODEL_PATH)
    model = Qwen2_5OmniForConditionalGeneration.from_pretrained(
        MODEL_PATH,
        dtype=torch.bfloat16,
        device_map="cuda:0",
    )
    model.eval()
    log.info("Loaded demo-realtime-model in %.1fs", time.time() - t0)


@app.get("/health")
def health():
    if model is None or processor is None:
        raise HTTPException(status_code=503, detail="model loading")
    return {"status": "ok", "model": SERVED_MODEL_NAME}


@app.get("/v1/models")
def list_models():
    return {
        "object": "list",
        "data": [{
            "id": SERVED_MODEL_NAME,
            "object": "model",
            "created": int(time.time()),
            "owned_by": "meridian-realtime",
        }],
    }


def _pcm16_bytes_to_float32(buf: bytes) -> np.ndarray:
    if not buf:
        return np.zeros(0, dtype=np.float32)
    if len(buf) % 2 == 1:
        buf = buf[:-1]
    return np.frombuffer(buf, dtype=np.int16).astype(np.float32) / 32768.0


def _generate_omni_reply(
    history: list[dict[str, Any]],
    instructions: str,
    speaker: str,
) -> tuple[str, np.ndarray]:
    sys_text = QWEN_OMNI_SYSTEM
    extra = (instructions or "").replace("Respond with interleaved text and audio.", "").strip()
    if extra:
        sys_text = sys_text + "\n" + extra

    conversation: list[dict[str, Any]] = [
        {"role": "system", "content": [{"type": "text", "text": sys_text}]}
    ]
    audios: list[np.ndarray] = []

    for turn in history[-8:]:
        if turn["kind"] == "audio":
            conversation.append({
                "role": turn["role"],
                "content": [{"type": "audio", "audio": "in_memory"}],
            })
            audios.append(turn["audio"])
        else:
            conversation.append({
                "role": turn["role"],
                "content": [{"type": "text", "text": turn["text"]}],
            })

    text_prompt = processor.apply_chat_template(
        conversation, add_generation_prompt=True, tokenize=False
    )
    inputs = processor(
        text=text_prompt,
        audio=audios if audios else None,
        return_tensors="pt",
        padding=True,
        use_audio_in_video=False,
    )
    inputs = inputs.to(model.device)
    for k, v in list(inputs.items()):
        if isinstance(v, torch.Tensor) and v.is_floating_point():
            inputs[k] = v.to(dtype=model.dtype)

    with torch.no_grad():
        text_ids, audio_out = model.generate(
            **inputs,
            speaker=speaker,
            generation_mode="audio",
            thinker_max_new_tokens=256,
            talker_do_sample=True,
        )

    prompt_len = inputs["input_ids"].shape[1]
    gen_ids = text_ids[:, prompt_len:]
    reply_text = processor.batch_decode(
        gen_ids, skip_special_tokens=True, clean_up_tokenization_spaces=False
    )[0].strip()

    if isinstance(audio_out, list):
        audio_out = audio_out[0]
    wav = audio_out.reshape(-1).detach().cpu().float().numpy()
    return reply_text, wav


@app.websocket("/v1/realtime")
async def realtime_ws(ws: WebSocket):
    await ws.accept()
    if model is None or processor is None:
        await ws.send_json({"type": "error", "error": {"message": "Model still loading"}})
        await ws.close(code=1013)
        return

    session_id = f"sess_{uuid.uuid4().hex[:12]}"
    instructions = ""
    speaker = DEFAULT_SPEAKER
    audio_buf = bytearray()
    history: list[dict[str, Any]] = []
    cancel_flag = False
    active_task: Optional[asyncio.Task] = None

    await ws.send_json({
        "type": "session.created",
        "session": {
            "id": session_id,
            "model": SERVED_MODEL_NAME,
            "output_modalities": ["text", "audio"],
            "audio": {
                "input": {"format": {"type": "audio/pcm", "rate": 16000}},
                "output": {"format": {"type": "audio/pcm", "rate": 24000}},
            },
        },
    })

    async def run_response(rid: str):
        nonlocal cancel_flag
        cancel_flag = False
        await ws.send_json({
            "type": "response.created",
            "response": {"id": rid, "status": "in_progress"},
        })
        try:
            async with infer_lock:
                reply_text, wav = await asyncio.to_thread(
                    _generate_omni_reply, list(history), instructions, speaker
                )
            if cancel_flag:
                await ws.send_json({
                    "type": "response.done",
                    "response": {"id": rid, "status": "cancelled"},
                })
                return

            if reply_text:
                history.append({"role": "assistant", "kind": "text", "text": reply_text})
                step = 12
                for i in range(0, len(reply_text), step):
                    if cancel_flag:
                        break
                    await ws.send_json({
                        "type": "response.output_text.delta",
                        "response_id": rid,
                        "delta": reply_text[i:i + step],
                    })

            if wav.size > 0 and not cancel_flag:
                pcm16 = (np.clip(wav, -1.0, 1.0) * 32767.0).astype(np.int16)
                chunk_samples = 4800  # 200ms @ 24kHz
                for i in range(0, pcm16.size, chunk_samples):
                    if cancel_flag:
                        break
                    chunk_b64 = base64.b64encode(pcm16[i:i + chunk_samples].tobytes()).decode("ascii")
                    await ws.send_json({
                        "type": "response.output_audio.delta",
                        "response_id": rid,
                        "delta": chunk_b64,
                    })
                    await asyncio.sleep(0)

            await ws.send_json({
                "type": "response.done",
                "response": {"id": rid, "status": "cancelled" if cancel_flag else "completed"},
            })
        except Exception as e:
            log.exception("Realtime generation error")
            await ws.send_json({"type": "error", "error": {"message": str(e)}})
            await ws.send_json({
                "type": "response.done",
                "response": {"id": rid, "status": "failed"},
            })

    try:
        while True:
            raw = await ws.receive_text()
            ev = json.loads(raw)
            ev_type = ev.get("type", "")

            if ev_type == "session.update":
                sess = ev.get("session") or {}
                if isinstance(sess.get("instructions"), str):
                    instructions = sess["instructions"]
                if isinstance(sess.get("voice"), str) and sess["voice"] in ("Chelsie", "Ethan"):
                    speaker = sess["voice"]
                await ws.send_json({"type": "session.updated", "session": {"id": session_id}})

            elif ev_type == "input_audio_buffer.append":
                b64 = ev.get("audio") or ""
                if b64:
                    audio_buf.extend(base64.b64decode(b64))

            elif ev_type == "input_audio_buffer.clear":
                audio_buf.clear()

            elif ev_type == "input_audio_buffer.commit":
                item_id = f"item_{uuid.uuid4().hex[:12]}"
                wav_in = _pcm16_bytes_to_float32(bytes(audio_buf))
                audio_buf.clear()
                if wav_in.size > 0:
                    history.append({"role": "user", "kind": "audio", "audio": wav_in})
                await ws.send_json({"type": "input_audio_buffer.committed", "item_id": item_id})

            elif ev_type == "conversation.item.create":
                item = ev.get("item") or {}
                role = item.get("role", "user")
                texts = []
                for part in item.get("content") or []:
                    if isinstance(part, dict) and part.get("text"):
                        texts.append(str(part["text"]))
                joined = "\n".join(texts).strip()
                if joined:
                    history.append({"role": role, "kind": "text", "text": joined})

            elif ev_type == "response.cancel":
                cancel_flag = True

            elif ev_type == "response.create":
                if active_task and not active_task.done():
                    cancel_flag = True
                    try:
                        await asyncio.wait_for(active_task, timeout=2.0)
                    except Exception:
                        pass
                rid = f"resp_{uuid.uuid4().hex[:12]}"
                active_task = asyncio.create_task(run_response(rid))

    except WebSocketDisconnect:
        cancel_flag = True
    except Exception as e:
        log.warning("WebSocket loop ended: %s", e)


if __name__ == "__main__":
    uvicorn.run(app, host=HOST, port=PORT, log_level="info")

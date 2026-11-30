import base64
import io
import json
import os
import threading
import time
from pathlib import Path
from typing import Optional

import torch
import uvicorn
from diffusers import QwenImage21Pipeline
from fastapi import FastAPI, File, Form, HTTPException, UploadFile
from PIL import Image
from pydantic import BaseModel

MODEL_PATH = os.environ.get("MODEL_PATH", "/srv/meridian/models/demo-image-model")
SERVED_MODEL_NAME = os.environ.get("SERVED_MODEL_NAME", "demo-image-turbo")
HOST = os.environ.get("HOST", "127.0.0.1")
PORT = int(os.environ.get("PORT", "18002"))
DEFAULT_TURBO_SIGMAS = [1.0, 0.978453, 0.95418, 0.926626, 0.89508, 0.845148, 0.704534, 0.414568]

app = FastAPI(title="Meridian demo-image-model Server")
_pipe = None
_sigmas = DEFAULT_TURBO_SIGMAS
_lock = threading.Lock()


def _align_dim(val: int, mult: int = 16, lo: int = 256, hi: int = 2048) -> int:
    val = max(lo, min(hi, int(val)))
    return max(lo, ((val + mult // 2) // mult) * mult)


def _parse_size(size: Optional[str]) -> tuple[int, int]:
    if not size or "x" not in size.lower():
        return 1024, 1024
    parts = size.lower().split("x", 1)
    try:
        return _align_dim(int(parts[0])), _align_dim(int(parts[1]))
    except ValueError:
        return 1024, 1024


def _load_pipeline():
    global _pipe, _sigmas
    t0 = time.time()
    mi = Path(MODEL_PATH) / "model_index.json"
    if mi.is_file():
        try:
            cfg = json.loads(mi.read_text())
            if isinstance(cfg.get("sample_sigmas"), list) and cfg["sample_sigmas"]:
                _sigmas = [float(x) for x in cfg["sample_sigmas"]]
        except Exception:
            pass
    print(f"[qwen-image-2.1] Loading {MODEL_PATH} in bfloat16 (sigmas={len(_sigmas)} steps)...", flush=True)
    pipe = QwenImage21Pipeline.from_pretrained(MODEL_PATH, torch_dtype=torch.bfloat16)
    pipe.to("cuda")
    _pipe = pipe
    print(f"[qwen-image-2.1] Ready in {time.time() - t0:.1f}s on {torch.cuda.get_device_name(0)}", flush=True)


def _generate(prompt: str, width: int, height: int, n: int = 1, seed: Optional[int] = None, image: Optional[Image.Image] = None) -> list[str]:
    if _pipe is None:
        raise HTTPException(status_code=503, detail="Model not loaded")
    out_b64 = []
    with _lock:
        for i in range(max(1, min(n, 4))):
            gen = None
            if seed is not None and seed >= 0:
                gen = torch.Generator(device="cuda").manual_seed(int(seed) + i)
            kwargs = {
                "prompt": prompt,
                "width": _align_dim(width),
                "height": _align_dim(height),
                "sigmas": _sigmas,
                "num_inference_steps": len(_sigmas),
                "true_cfg_scale": 1.0,
                "use_kv_cache": True,
                "generator": gen,
            }
            if image is not None:
                kwargs["image"] = image
            with torch.inference_mode():
                result = _pipe(**kwargs)
            img = result.images[0]
            buf = io.BytesIO()
            img.save(buf, format="PNG")
            out_b64.append(base64.b64encode(buf.getvalue()).decode("ascii"))
    return out_b64


class ImageGenRequest(BaseModel):
    model: Optional[str] = None
    prompt: str
    n: int = 1
    size: Optional[str] = "1024x1024"
    response_format: Optional[str] = "b64_json"
    seed: Optional[int] = None


class SDTxt2ImgRequest(BaseModel):
    prompt: str
    negative_prompt: Optional[str] = None
    width: int = 1024
    height: int = 1024
    steps: Optional[int] = None
    cfg_scale: Optional[float] = None
    batch_size: int = 1
    seed: Optional[int] = -1


@app.get("/health")
def health():
    if _pipe is None:
        raise HTTPException(status_code=503, detail="loading")
    return {"status": "ok", "model": SERVED_MODEL_NAME, "steps": len(_sigmas), "dtype": "bfloat16"}


@app.get("/v1/models")
def list_models():
    return {"object": "list", "data": [{"id": SERVED_MODEL_NAME, "object": "model", "owned_by": "meridian-image"}]}


@app.post("/v1/images/generations")
def images_generations(req: ImageGenRequest):
    w, h = _parse_size(req.size)
    imgs = _generate(req.prompt, w, h, n=req.n, seed=req.seed)
    return {"created": int(time.time()), "data": [{"b64_json": b} for b in imgs]}


@app.post("/v1/images/edits")
async def images_edits(
    prompt: str = Form(...),
    image: UploadFile = File(...),
    n: int = Form(1),
    size: str = Form("1024x1024"),
    seed: Optional[int] = Form(None),
):
    raw = await image.read()
    pil = Image.open(io.BytesIO(raw)).convert("RGB")
    w, h = _parse_size(size)
    imgs = _generate(prompt, w, h, n=n, seed=seed, image=pil)
    return {"created": int(time.time()), "data": [{"b64_json": b} for b in imgs]}


@app.post("/sdapi/v1/txt2img")
def sd_txt2img(req: SDTxt2ImgRequest):
    imgs = _generate(req.prompt, req.width, req.height, n=req.batch_size, seed=req.seed)
    return {"images": imgs, "parameters": {"width": _align_dim(req.width), "height": _align_dim(req.height), "steps": len(_sigmas)}, "info": SERVED_MODEL_NAME}


if __name__ == "__main__":
    _load_pipeline()
    uvicorn.run(app, host=HOST, port=PORT, log_level="info")

~/.local/bin/llama-server \
  -m ~/.local/share/models/bge-m3/bge-m3-f16.gguf \
  --embedding --pooling cls \
  --alias bge-m3-mac --port 18083

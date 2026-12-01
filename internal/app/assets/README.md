# Embedded assets

`cl100k_base.tiktoken` is the `cl100k_base` BPE rank table published by OpenAI
for [tiktoken](https://github.com/openai/tiktoken) (MIT License), byte-identical
to `https://openaipublic.blob.core.windows.net/encodings/cl100k_base.tiktoken`
(SHA-256 `223921b76ee99bde995b7ff738513eef100fb51d18c93597a113bcffe865b2a7`).

It is embedded so token counting works offline and AgentTrack never downloads
it at run time.

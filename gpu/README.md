# GPU modules

This directory holds optional modules for hardware acceleration, such as NVENC and Vulkan.
Each GPU interface gets its own Go module in its own subdirectory:

- [browser](browser/README.md) reads, writes, scales and blurs video with the hardware that a web browser can use.
- [nvidia](nvidia/README.md) reads and writes video with NVIDIA graphics cards.

Refer to [DETAILS.md](../DETAILS.md#modules) for the rules.

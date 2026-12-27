# GPU modules

This directory holds optional modules for hardware acceleration, such as NVENC and Vulkan.
Each GPU interface gets its own Go module in its own subdirectory:

- [nvidia](nvidia/README.md) reads video with NVIDIA graphics cards.
- [browser](browser/README.md) reads and writes video with the hardware that a web browser can use.

Refer to [DETAILS.md](../DETAILS.md#modules) for the rules.

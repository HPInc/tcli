## Overview

When running examples from here, consider the following:
- Keep in mind that you are running these against a shared internet server.
- Example scripts are data driven and will be influenced by the api results at the time.
- Take a moment to read and understand the scripts before you run them.
- For extended testing, use servers that you trust and control.

Clone this project, then from the source root, do `make install` and run `./example/example.sh` to try the
example provided in [README.md](/README.md#working-example).

### Powers of two

From the repository root, compute 2 raised to the power of 128:

```sh
tcli utils echo -data 128 -format "$(cat examples/ipow2.jq)"
```

The expression multiplies by two repeatedly using arbitrary-size integer
arithmetic, so the result retains all its digits. Replace `128` with any
non-negative integer exponent.

### Add aws pubsub as a module
See [extending support for custom commands](/examples/_pubsub/README.md)

### References
- [README.md](/README.md)
- [Pipeline example explanation](/docs/pipelines.md)
- [how to build and run](/docs/build_and_run.md)
- Format
  - [jq lang](https://github.com/jqlang/jq/wiki/jq-Language-Description)
  - [gojq use as library](https://github.com/itchyny/gojq?tab=readme-ov-file#usage-as-a-library)

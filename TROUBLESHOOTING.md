# Troubleshooting

Exit code `2` indicates a usage or runtime error. Below are common messages and their fixes.

### Usage Errors

- `"baseline" is required`: You did not provide the required `--baseline` flag. (Reproduced)
- `negative thresholds`: You provided a negative value for a threshold flag. (Reproduced)
- `"--inclusion-fee" and "--max-total-fee" without "--execute"`: These flags require `--execute` to be set. (Reproduced)
- `"--execute-only" without "--execute"`: You named functions to execute but did not provide the `--execute` flag. (Reproduced)

### Runtime Errors

- `is not a Soroban RPC endpoint`: The URL provided does not respond to required Soroban RPC methods. (Reproduced)
- `unsupported schema_version`: The snapshot file uses an incompatible schema version. (Reproduced)
- `function names must be unique`: Your fixture or new snapshot contains duplicate function names. (Reproduced)
- `expired`: Transaction time-bound expired. (Reproduced)
- `the RPC did not answer`: The final status check request failed. (Reproduced)
- `cannot be written`: The output file path is a directory, read-only, or the disk is full. (Reproduced)
- `was not found yet after`: Transaction not found within the timeout period. (Reproduced)
- `failed lookup`: Network caps could not be fetched. (Reproduced)
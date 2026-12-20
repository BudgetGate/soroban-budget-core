# Troubleshooting

## Budget calculation failure (Exit code 2)

### `rpc returned error: %s`
**Cause**: The Soroban RPC returned an error response.
**Fix**: Check the error code and message provided by the RPC node.

### `failed to decode entry XDR`
**Cause**: The XDR returned by the RPC is invalid or malformed.
**Fix**: Ensure the RPC node is synced and healthy.

### `failed to decode response`
**Cause**: The response from the RPC was not valid JSON.
**Fix**: Verify the RPC endpoint URL is correct and the server is reachable.

### `no protocolVersion`
**Cause**: The `getNetwork` RPC call did not include a `protocolVersion`.
**Fix**: Use a supported Soroban RPC version.

### `no passphrase`
**Cause**: The `getNetwork` RPC call did not include a `passphrase`.
**Fix**: Check the network configuration of the RPC endpoint.

### `no limit for ReadEntries`
**Cause**: The RPC response lacked a limit for read entries.
**Fix**: Ensure you are using a network with defined budget caps.

### `no limit for CPUInstructions`
**Cause**: The RPC response lacked a limit for CPU instructions.
**Fix**: Ensure you are using a network with defined budget caps.
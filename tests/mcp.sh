#!/bin/sh
set -eu
endpoint="${1:-http://127.0.0.1:8182}/mcp"
rpc(){
 curl --fail --silent --show-error -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2025-06-18' --data "$1" "$endpoint"
 printf '\n'
}
rpc '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"local-demo","version":"1"}}}'
rpc '{"jsonrpc":"2.0","method":"notifications/initialized"}'
rpc '{"jsonrpc":"2.0","id":2,"method":"resources/list"}'
rpc '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"help","arguments":{"query":"phase"}}}'
rpc '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_opportunities","arguments":{"id":100}}}'

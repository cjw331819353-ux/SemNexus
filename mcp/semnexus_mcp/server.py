import argparse
import logging

from mcp.server.mcpserver import MCPServer

from semnexus_mcp import prompts, resources, tools
from semnexus_mcp.guides import SERVER_INSTRUCTIONS


def build_server() -> MCPServer:
    mcp = MCPServer("semnexus", instructions=SERVER_INSTRUCTIONS, version="0.2.0")
    tools.register(mcp)
    resources.register(mcp)
    prompts.register(mcp)
    return mcp


def main() -> None:
    parser = argparse.ArgumentParser("semnexus-mcp")
    parser.add_argument("--transport", choices=["stdio", "streamable-http", "sse"], default="stdio")
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=8001)
    args = parser.parse_args()
    logging.getLogger("httpx").setLevel(logging.WARNING)
    mcp = build_server()
    if args.transport == "stdio":
        mcp.run("stdio")
    else:
        mcp.run(args.transport, host=args.host, port=args.port)


if __name__ == "__main__":
    main()

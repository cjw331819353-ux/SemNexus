"""引擎 gRPC 服務入口。

semnexus-engine                  # 監聽 0.0.0.0:50051（SEMNEXUS_ENGINE_PORT）
semnexus-engine --port 50052
"""

import argparse
import logging
import signal
from concurrent import futures

import grpc
import jieba

from semnexus_engine.config import get_settings
from semnexus_engine.servicer import EngineServicer
from semnexus_proto.engine.v1 import engine_pb2_grpc as pb_grpc

log = logging.getLogger("semnexus.engine")

# 請求 / 響應上限：內聯大段文本與批量向量
_MAX_MSG = 32 * 1024 * 1024


def build_server(servicer: EngineServicer, address: str, workers: int) -> tuple[grpc.Server, int]:
    """創建並綁定 gRPC 服務（不啟動），返回 (server, 實際端口)；端口傳 0 時由系統分配。"""
    server = grpc.server(
        futures.ThreadPoolExecutor(max_workers=workers),
        options=[
            ("grpc.max_receive_message_length", _MAX_MSG),
            ("grpc.max_send_message_length", _MAX_MSG),
        ],
    )
    pb_grpc.add_EngineServiceServicer_to_server(servicer, server)
    port = server.add_insecure_port(address)
    return server, port


def main() -> None:
    s = get_settings()
    p = argparse.ArgumentParser("semnexus-engine")
    p.add_argument("--host", default=s.engine_host)
    p.add_argument("--port", type=int, default=s.engine_port)
    a = p.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
    jieba.initialize()  # 預熱，避免第一個請求承擔詞典加載時間

    server, _ = build_server(EngineServicer(), f"{a.host}:{a.port}", s.engine_workers)
    server.start()
    log.info("engine listening on %s:%s (core=%s)", a.host, a.port, s.core_url)

    def _stop(*_):
        server.stop(grace=5)

    signal.signal(signal.SIGTERM, _stop)
    signal.signal(signal.SIGINT, _stop)
    server.wait_for_termination()


if __name__ == "__main__":
    main()

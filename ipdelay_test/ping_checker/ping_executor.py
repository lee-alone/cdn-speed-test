"""
Ping 执行引擎模块 (Ping Executor)
负责调用系统底层 Ping 命令，实时捕获并流式解析每轮探测结果。
支持 Windows 与 Unix/Linux 系统，支持高并发多目标批量探测。
"""

import os
import platform
import re
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor, as_completed
from typing import Callable, List, Optional, Tuple

from .config import CheckerConfig
from .models import PingSample, TargetHost


class PingExecutor:
    """系统 Ping 命令执行与流式输出解析器"""

    def __init__(self, timeout_ms: int = 1000):
        self.timeout_ms = timeout_ms
        self.is_windows = platform.system().lower() == "windows"

    def _build_command(self, target: TargetHost, count: int) -> List[str]:
        """根据操作系统构建对应的 ping 命令参数"""
        ip = target.ip
        if self.is_windows:
            # Windows 平台: -n 探测次数, -w 超时时间(ms)
            cmd = ["ping", "-n", str(count), "-w", str(self.timeout_ms)]
            if target.version == 6:
                cmd.append("-6")
            elif target.version == 4:
                cmd.append("-4")
            cmd.append(ip)
            return cmd
        else:
            # Linux / macOS 平台: -c 探测次数, -W 超时时间(秒)
            timeout_sec = max(1, self.timeout_ms // 1000)
            cmd = ["ping", "-c", str(count), "-W", str(timeout_sec)]
            if target.version == 6:
                # 某些 Linux 发行版使用 ping6
                cmd[0] = "ping6" if os.path.exists("/bin/ping6") or os.path.exists("/usr/bin/ping6") else "ping"
            cmd.append(ip)
            return cmd

    def _parse_line(self, line: str, current_seq: int) -> Optional[PingSample]:
        """
        解析单行 Ping 输出内容。
        返回 PingSample 或 None (如为题头/汇总等辅助行)。
        """
        line_clean = line.strip()
        if not line_clean:
            return None

        # 1. 成功回复匹配: 时间=163ms 或 time=163ms 或 时间<1ms
        rtt_match = re.search(r'(?:时间|time)\s*([=<])\s*([\d\.]+)\s*ms', line_clean, re.IGNORECASE)
        if rtt_match:
            op, val = rtt_match.groups()
            try:
                rtt = 0.5 if op == "<" and float(val) <= 1.0 else float(val)
                return PingSample(seq=current_seq, success=True, rtt_ms=rtt)
            except ValueError:
                pass

        # 2. 超时 / 丢包 / 无法访问等错误信息匹配
        loss_keywords = (
            "请求超时",
            "timed out",
            "无法访问",
            "unreachable",
            "传输失败",
            "general failure",
            "生存时间已过期",
            "ttl expired",
            "100% 丢失",
            "100% loss",
        )
        line_lower = line_clean.lower()
        if any(kw in line_lower for kw in loss_keywords):
            return PingSample(
                seq=current_seq,
                success=False,
                rtt_ms=None,
                error_message=line_clean,
            )

        return None

    def ping_target(
        self,
        target: TargetHost,
        count: int,
        progress_callback: Optional[Callable[[TargetHost, int, int, PingSample], None]] = None,
    ) -> List[PingSample]:
        """
        对单个目标执行指定次数的 Ping 检测，并实时流式收集样本。
        """
        command = self._build_command(target, count)
        samples: List[PingSample] = []
        seq_counter = 0

        # 设置适宜的编码
        encoding = "cp936" if self.is_windows else "utf-8"

        try:
            process = subprocess.Popen(
                command,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
                encoding=encoding,
                errors="replace",
                bufsize=1,
            )

            # 逐行读取探测输出
            assert process.stdout is not None
            for line in process.stdout:
                sample = self._parse_line(line, seq_counter + 1)
                if sample is not None:
                    seq_counter += 1
                    samples.append(sample)
                    if progress_callback:
                        progress_callback(target, seq_counter, count, sample)

                if seq_counter >= count:
                    # 已达预期探测次数
                    break

            process.stdout.close()
            process.wait()

        except Exception as e:
            # 进程启动或执行异常
            sample = PingSample(
                seq=seq_counter + 1,
                success=False,
                error_message=f"Ping 启动失败: {str(e)}",
            )
            samples.append(sample)

        # 若因某些异常导致未收集足额样本，补充超时样本至总数
        while len(samples) < count:
            seq_counter += 1
            samples.append(
                PingSample(
                    seq=seq_counter,
                    success=False,
                    error_message="无响应或异常中断",
                )
            )

        return samples


def execute_batch_pings(
    targets: List[TargetHost],
    config: CheckerConfig,
    progress_callback: Optional[Callable[[TargetHost, int, int, PingSample], None]] = None,
) -> List[Tuple[TargetHost, List[PingSample]]]:
    """
    使用线程池并发执行所有目标的 Ping 检测。
    """
    executor = PingExecutor(timeout_ms=config.timeout_ms)
    results: List[Tuple[TargetHost, List[PingSample]]] = []

    # 限制并发数不超过目标数
    worker_count = min(config.concurrency, max(1, len(targets)))

    with ThreadPoolExecutor(max_workers=worker_count) as pool:
        future_to_target = {
            pool.submit(
                executor.ping_target,
                target,
                config.ping_count,
                progress_callback,
            ): target
            for target in targets
        }

        for future in as_completed(future_to_target):
            target = future_to_target[future]
            try:
                samples = future.result()
                results.append((target, samples))
            except Exception as e:
                # 降级处理单节点严重错误
                empty_samples = [
                    PingSample(seq=i + 1, success=False, error_message=str(e))
                    for i in range(config.ping_count)
                ]
                results.append((target, empty_samples))

    # 按原始 targets 顺序返回
    target_order = {t.ip: idx for idx, t in enumerate(targets)}
    results.sort(key=lambda item: target_order.get(item[0].ip, 9999))
    return results

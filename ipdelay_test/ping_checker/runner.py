"""
质量检测业务编排模块 (Workflow Runner / Orchestrator)
负责协调各独立组件：从加载目标、并发执行探测、数据统计到最终报表落盘。
"""

import threading
from datetime import datetime
from pathlib import Path
from typing import Dict, List, Tuple

from .config import CheckerConfig
from .models import HostStatistics, OverallReport, PingSample, TargetHost
from .ping_executor import execute_batch_pings
from .report_generator import ReportGenerator
from .stats_calculator import StatsCalculator
from .target_loader import load_targets_from_file


class ProgressTracker:
    """多线程并发探测进度跟踪器"""

    def __init__(self, targets: List[TargetHost], total_per_target: int):
        self.lock = threading.Lock()
        self.total_per_target = total_per_target
        self.progress: Dict[str, int] = {t.ip: 0 for t in targets}
        self.success_count: Dict[str, int] = {t.ip: 0 for t in targets}
        self.total_targets = len(targets)

    def on_sample(self, target: TargetHost, current: int, total: int, sample: PingSample) -> None:
        """接收单次探测回调并更新展示"""
        with self.lock:
            self.progress[target.ip] = current
            if sample.success:
                self.success_count[target.ip] += 1

            # 简明单行刷新或周期性打印
            completed_nodes = sum(1 for c in self.progress.values() if c >= total)
            sum_pings = sum(self.progress.values())
            total_pings = self.total_targets * total

            status = f"{sample.rtt_ms:.0f}ms" if sample.success and sample.rtt_ms is not None else "丢包"
            tag_display = f"[{target.tag}] " if target.tag else ""
            print(
                f"\r>> [{sum_pings}/{total_pings} ({sum_pings*100//total_pings}%)] "
                f"当前: {tag_display}{target.ip} ({current}/{total}) -> {status:<6} "
                f"| 已完成节点: {completed_nodes}/{self.total_targets}",
                end="",
                flush=True,
            )


def run_quality_check(config: CheckerConfig) -> Tuple[OverallReport, List[Path]]:
    """
    运行完整的 IP 质量检测工作流。
    返回: (OverallReport, 生成的报告文件路径列表)
    """
    start_time = datetime.now()
    print("=" * 80)
    print("🚀 开始执行 IP 质量检测...")
    print(f"📁 目标列表文件: {config.input_file.resolve()}")
    print(f"🔢 单节点探测轮次: {config.ping_count} 次")
    print(f"⚡ 并发检测通道: {config.concurrency} 个目标并行")
    print(f"⏱️ 单次超时设置: {config.timeout_ms} ms")
    print("=" * 80)

    # 1. 加载待检测目标
    targets = load_targets_from_file(config.input_file)
    print(f"✅ 成功加载 {len(targets)} 个待检测目标 IP：")
    for idx, t in enumerate(targets, start=1):
        tag_str = f" [分组: {t.tag}]" if t.tag else ""
        print(f"   {idx}. {t.ip} (IPv{t.version}){tag_str}")
    print("-" * 80)

    # 2. 并发执行探测
    print(f"📡 正在启动高频 Ping 探测 (共 {len(targets) * config.ping_count} 次请求)...")
    tracker = ProgressTracker(targets, config.ping_count)

    raw_results = execute_batch_pings(
        targets=targets,
        config=config,
        progress_callback=tracker.on_sample,
    )
    print("\n✅ 所有目标探测已完成！正在计算指标与分析网络质量...")

    # 3. 统计指标计算
    stats_list: List[HostStatistics] = []
    for target, samples in raw_results:
        stats = StatsCalculator.calculate_host_statistics(target, samples)
        stats_list.append(stats)

    end_time = datetime.now()
    report = OverallReport(
        title="网络 IP 质量检测综合评估报告",
        start_time=start_time,
        end_time=end_time,
        target_count=len(targets),
        ping_count_per_target=config.ping_count,
        concurrency=config.concurrency,
        results=stats_list,
    )

    # 4. 控制台摘要
    ReportGenerator.print_console_summary(report)

    # 5. 生成报告文件
    generated_files: List[Path] = []
    timestamp_str = end_time.strftime("%Y%m%d_%H%M%S")
    out_dir = config.output_dir
    out_dir.mkdir(parents=True, exist_ok=True)

    if config.generate_markdown:
        md_file = out_dir / f"ping_report_{timestamp_str}.md"
        ReportGenerator.generate_markdown_report(report, md_file)
        # 同时写入一份 latest.md 便于查阅
        latest_md = out_dir / "latest_ping_report.md"
        ReportGenerator.generate_markdown_report(report, latest_md)
        generated_files.append(md_file)
        generated_files.append(latest_md)
        print(f"📄 Markdown 详细报告已保存至: {md_file.resolve()}")

    if config.generate_html:
        html_file = out_dir / f"ping_report_{timestamp_str}.html"
        ReportGenerator.generate_html_report(report, html_file)
        latest_html = out_dir / "latest_ping_report.html"
        ReportGenerator.generate_html_report(report, latest_html)
        generated_files.append(html_file)
        generated_files.append(latest_html)
        print(f"🌐 HTML 可视化报告已保存至: {html_file.resolve()}")

    if config.generate_json:
        json_file = out_dir / f"ping_report_{timestamp_str}.json"
        ReportGenerator.generate_json_report(report, json_file)
        generated_files.append(json_file)
        print(f"📦 JSON 数据文件已保存至: {json_file.resolve()}")

    print("=" * 80)
    print("✨ 检测与报告生成全部完成！")
    return report, generated_files

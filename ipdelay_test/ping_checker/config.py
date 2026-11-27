"""
配置管理模块 (Configuration Management)
管理检测参数、并发控制、输出路径及命令行解析。
"""

import argparse
from dataclasses import dataclass
from pathlib import Path


@dataclass
class CheckerConfig:
    """检测器全局配置"""
    input_file: Path = Path("ip.txt")
    ping_count: int = 200
    timeout_ms: int = 1000
    concurrency: int = 5
    output_dir: Path = Path("reports")
    generate_markdown: bool = True
    generate_html: bool = True
    generate_json: bool = True


def parse_arguments() -> CheckerConfig:
    """
    解析命令行参数，未指定的参数使用默认值。
    """
    parser = argparse.ArgumentParser(
        description="IP 质量检测工具 (200次高频Ping与多维度质量分析报告生成器)",
        formatter_class=argparse.ArgumentDefaultsHelpFormatter,
    )

    parser.add_argument(
        "-f", "--file",
        dest="input_file",
        type=Path,
        default=Path("ip.txt"),
        help="包含待测 IP 地址的文件路径",
    )
    parser.add_argument(
        "-c", "--count",
        dest="ping_count",
        type=int,
        default=200,
        help="每个 IP 执行 Ping 探测的次数",
    )
    parser.add_argument(
        "-t", "--timeout",
        dest="timeout_ms",
        type=int,
        default=1000,
        help="单次 Ping 超时时间 (毫秒)",
    )
    parser.add_argument(
        "-j", "--concurrency",
        dest="concurrency",
        type=int,
        default=5,
        help="并发检测的目标数量 (加快多IP的测试速度)",
    )
    parser.add_argument(
        "-o", "--output-dir",
        dest="output_dir",
        type=Path,
        default=Path("reports"),
        help="检测报告输出目录",
    )
    parser.add_argument(
        "--no-html",
        dest="generate_html",
        action="store_false",
        help="禁用 HTML 可视化报告生成",
    )
    parser.add_argument(
        "--no-md",
        dest="generate_markdown",
        action="store_false",
        help="禁用 Markdown 报告生成",
    )
    parser.add_argument(
        "--no-json",
        dest="generate_json",
        action="store_false",
        help="禁用 JSON 数据导出",
    )

    args = parser.parse_args()

    return CheckerConfig(
        input_file=args.input_file,
        ping_count=args.ping_count,
        timeout_ms=args.timeout_ms,
        concurrency=args.concurrency,
        output_dir=args.output_dir,
        generate_markdown=args.generate_markdown,
        generate_html=args.generate_html,
        generate_json=args.generate_json,
    )

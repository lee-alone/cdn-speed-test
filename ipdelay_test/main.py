#!/usr/bin/env python3
"""
IP 质量检测主程序入口 (Main Entrypoint)
用法示例:
    python main.py                    # 默认使用 ip.txt 检测 200 次并生成报告
    python main.py -f new_ips.txt     # 指定其他待测 IP 文件
    python main.py -c 50 -j 8         # 检测 50 次，8 并发加速
"""

import sys
from ping_checker.config import parse_arguments
from ping_checker.runner import run_quality_check


def main() -> None:
    config = parse_arguments()
    try:
        run_quality_check(config)
    except KeyboardInterrupt:
        print("\n\n⚠️ 用户手动中断检测操作。已退出。")
        sys.exit(130)
    except Exception as e:
        print(f"\n❌ [错误] 检测执行失败: {e}", file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()

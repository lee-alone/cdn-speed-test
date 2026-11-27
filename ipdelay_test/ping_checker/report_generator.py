"""
报告生成模块 (Report Generator)
负责将检测结果渲染输出为控制台彩色表格、Markdown 文档、HTML 可视化仪表盘及 JSON 数据。
"""

import json
from datetime import datetime
from pathlib import Path
from typing import List

from .models import HostStatistics, OverallReport


class ReportGenerator:
    """多格式报告生成器"""

    @staticmethod
    def print_console_summary(report: OverallReport) -> None:
        """在控制台打印美观的摘要表格"""
        sep_line = "=" * 115
        sub_sep = "-" * 115

        print("\n" + sep_line)
        print(f"📊 IP 质量检测结果汇总 (每目标 {report.ping_count_per_target} 次探测)")
        print(f"⏱️ 测试周期: {report.start_time.strftime('%Y-%m-%d %H:%M:%S')} ~ {report.end_time.strftime('%H:%M:%S')} | 共检测目标: {report.target_count} 个")
        print(sep_line)

        header = f"{'标签/分组':<10} {'目标 IP 地址':<40} {'丢包率':<9} {'平均延迟':<10} {'抖动(Std)':<10} {'最小/最大':<16} {'评分':<6} {'评级'}"
        print(header)
        print(sub_sep)

        # 按评分降序排列
        sorted_results = sorted(report.results, key=lambda s: s.quality_score, reverse=True)

        for s in sorted_results:
            tag_str = s.target.tag or "-"
            ip_str = s.target.ip
            loss_str = f"{s.loss_rate:.1f}%"
            avg_str = f"{s.avg_rtt:.1f}ms" if s.avg_rtt is not None else "-"
            jitter_str = f"{s.jitter:.1f}ms" if s.jitter is not None else "-"
            min_max_str = f"{s.min_rtt or 0:.0f}/{s.max_rtt or 0:.0f}ms" if s.min_rtt is not None else "-/-"
            score_str = f"{s.quality_score}分"

            # 简写评级
            grade_short = s.quality_grade.split()[0]

            print(f"{tag_str:<10} {ip_str:<40} {loss_str:<9} {avg_str:<10} {jitter_str:<10} {min_max_str:<16} {score_str:<6} {grade_short} ({s.quality_comment})")

        print(sep_line + "\n")

    @staticmethod
    def generate_markdown_report(report: OverallReport, output_file: Path) -> Path:
        """生成 Markdown 格式的详细检测报告"""
        sorted_results = sorted(report.results, key=lambda s: s.quality_score, reverse=True)
        lines = [
            f"# 🌐 网络 IP 质量检测评估报告",
            "",
            f"> **生成时间**: {report.end_time.strftime('%Y-%m-%d %H:%M:%S')}  ",
            f"> **检测规模**: 共 {report.target_count} 个节点，每个节点持续采样 **{report.ping_count_per_target} 次 Ping**  ",
            f"> **耗时**: {(report.end_time - report.start_time).total_seconds():.1f} 秒 | **并发工作流**: {report.concurrency}",
            "",
            "---",
            "",
            "## 🏆 综合质量排名与关键指标",
            "",
            "| 排名 | 分组/标签 | 目标 IP 地址 | 综合评分 | 质量评级 | 丢包率 | 平均延迟 | 延迟抖动 | 极值 (Min/Max) | 状态评述 |",
            "| :---: | :---: | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :--- |",
        ]

        for rank, s in enumerate(sorted_results, start=1):
            tag_str = s.target.tag or "-"
            avg_str = f"{s.avg_rtt:.1f} ms" if s.avg_rtt is not None else "N/A"
            jitter_str = f"{s.jitter:.1f} ms" if s.jitter is not None else "N/A"
            min_max_str = f"{s.min_rtt:.1f} / {s.max_rtt:.1f} ms" if s.min_rtt is not None else "N/A"
            loss_str = f"**{s.loss_rate:.1f}%**" if s.loss_rate > 0 else "0.0%"

            lines.append(
                f"| {rank} | `{tag_str}` | `{s.target.ip}` | **{s.quality_score}** | {s.quality_grade} | {loss_str} | {avg_str} | {jitter_str} | {min_max_str} | {s.quality_comment} |"
            )

        lines.extend([
            "",
            "---",
            "",
            "## 📌 最佳优质节点推荐",
            "",
        ])

        top_nodes = [s for s in sorted_results if s.quality_score >= 80]
        if top_nodes:
            lines.append("以下节点在本次检测中表现优异，丢包率极低且延迟稳定：")
            for idx, n in enumerate(top_nodes[:3], start=1):
                avg_display = f"{n.avg_rtt:.1f}ms" if n.avg_rtt is not None else "N/A"
                lines.append(f"- **Top {idx}**: `{n.target.ip}`（标签: `{n.target.tag or '无'}`）- 评分: **{n.quality_score}**，平均延迟: **{avg_display}**，丢包率: **{n.loss_rate:.1f}%**")
        else:
            lines.append("> ⚠️ 本次测试中暂无评分达到 80 分以上的优质节点，建议检查本地网络环境或更换可用 IP 列表。")

        lines.extend([
            "",
            "---",
            "",
            "## 📐 评测标准与评分规则说明",
            "",
            "- **采样量级**: 200 次 Ping 连续采样，能有效捕捉偶发丢包与高峰抖动现象。",
            "- **网络抖动 (Jitter)**: 计算所有往返时延 (RTT) 的总体标准差，反映线路稳定平滑程度，抖动越小游戏与流媒体体验越顺畅。",
            "- **评级维度**:",
            "  - **优秀 (A+)**: 0% 丢包，平均延迟 ≤ 80ms，抖动 ≤ 8ms，得分 ≥ 90。",
            "  - **良好 (A)**: 丢包 ≤ 2%，网络稳定，得分 ≥ 80。",
            "  - **一般 (B)**: 丢包 ≤ 10%，中等延迟或有轻微抖动，得分 ≥ 60。",
            "  - **较差 (C)**: 丢包 10%~30%，抖动剧烈，得分 35~59。",
            "  - **不可用 (F)**: 丢包 > 30% 或完全离线无回复，得分 < 35。",
            "",
            "---",
            f"*本报告由 IP Quality Checker 自动生成*",
        ])

        output_file.parent.mkdir(parents=True, exist_ok=True)
        output_file.write_text("\n".join(lines), encoding="utf-8")
        return output_file

    @staticmethod
    def generate_html_report(report: OverallReport, output_file: Path) -> Path:
        """生成交互式现代化 HTML 可视化报告"""
        sorted_results = sorted(report.results, key=lambda s: s.quality_score, reverse=True)

        # 构建表格内容
        rows_html = []
        for rank, s in enumerate(sorted_results, start=1):
            tag_str = s.target.tag or "-"
            avg_str = f"{s.avg_rtt:.1f} ms" if s.avg_rtt is not None else "N/A"
            jitter_str = f"{s.jitter:.1f} ms" if s.jitter is not None else "N/A"
            min_max = f"{s.min_rtt or 0} / {s.max_rtt or 0} ms" if s.min_rtt is not None else "N/A"

            # 徽章样式类名
            if s.quality_score >= 90:
                badge_class = "badge-success"
            elif s.quality_score >= 80:
                badge_class = "badge-primary"
            elif s.quality_score >= 60:
                badge_class = "badge-warning"
            else:
                badge_class = "badge-danger"

            # 丢包率颜色
            loss_style = "color: #dc3545; font-weight: bold;" if s.loss_rate > 5 else ("color: #ffc107;" if s.loss_rate > 0 else "color: #28a745;")

            row = f"""
            <tr>
                <td style="text-align:center; font-weight:bold;">{rank}</td>
                <td><span class="tag">{tag_str}</span></td>
                <td><code class="ip-code">{s.target.ip}</code></td>
                <td style="text-align:center;">
                    <div class="score-circle {badge_class}">{s.quality_score}</div>
                </td>
                <td style="text-align:center;"><span class="badge {badge_class}">{s.quality_grade}</span></td>
                <td style="text-align:center; {loss_style}">{s.loss_rate:.1f}%</td>
                <td style="text-align:right;">{avg_str}</td>
                <td style="text-align:right;">{jitter_str}</td>
                <td style="text-align:right; color:#666;">{min_max}</td>
                <td><small>{s.quality_comment}</small></td>
            </tr>
            """
            rows_html.append(row)

        html_content = f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>IP 质量检测报告 - 200次 Ping 探测</title>
    <style>
        :root {{
            --bg-color: #f8fafc;
            --card-bg: #ffffff;
            --text-main: #1e293b;
            --text-sub: #64748b;
            --border-color: #e2e8f0;
            --primary: #3b82f6;
            --success: #10b981;
            --warning: #f59e0b;
            --danger: #ef4444;
        }}
        body {{
            font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif;
            background-color: var(--bg-color);
            color: var(--text-main);
            margin: 0;
            padding: 30px 20px;
        }}
        .container {{
            max-width: 1200px;
            margin: 0 auto;
        }}
        .header {{
            background: linear-gradient(135deg, #1e3a8a 0%, #3b82f6 100%);
            color: white;
            padding: 30px;
            border-radius: 12px;
            box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
            margin-bottom: 25px;
        }}
        .header h1 {{ margin: 0 0 10px 0; font-size: 26px; }}
        .header p {{ margin: 0; opacity: 0.9; font-size: 14px; line-height: 1.6; }}
        .stats-grid {{
            display: grid;
            grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
            gap: 15px;
            margin-bottom: 25px;
        }}
        .stat-card {{
            background: var(--card-bg);
            padding: 20px;
            border-radius: 10px;
            border: 1px solid var(--border-color);
            box-shadow: 0 1px 3px rgba(0,0,0,0.05);
        }}
        .stat-label {{ font-size: 13px; color: var(--text-sub); margin-bottom: 6px; }}
        .stat-value {{ font-size: 24px; font-weight: bold; color: var(--text-main); }}
        .card {{
            background: var(--card-bg);
            border-radius: 12px;
            border: 1px solid var(--border-color);
            padding: 25px;
            box-shadow: 0 1px 3px rgba(0,0,0,0.05);
            margin-bottom: 25px;
            overflow-x: auto;
        }}
        table {{
            width: 100%;
            border-collapse: collapse;
            font-size: 14px;
        }}
        th, td {{
            padding: 12px 14px;
            text-align: left;
            border-bottom: 1px solid var(--border-color);
        }}
        th {{
            background-color: #f1f5f9;
            font-weight: 600;
            color: var(--text-sub);
        }}
        tr:hover {{ background-color: #f8fafc; }}
        .ip-code {{
            background-color: #f1f5f9;
            padding: 2px 6px;
            border-radius: 4px;
            font-family: Consolas, Monaco, monospace;
            font-size: 13px;
        }}
        .tag {{
            background-color: #e0f2fe;
            color: #0369a1;
            padding: 2px 8px;
            border-radius: 12px;
            font-size: 12px;
            font-weight: 500;
        }}
        .badge {{
            padding: 4px 8px;
            border-radius: 6px;
            font-size: 12px;
            font-weight: 600;
            display: inline-block;
        }}
        .badge-success {{ background-color: #d1fae5; color: #065f46; }}
        .badge-primary {{ background-color: #dbeafe; color: #1e40af; }}
        .badge-warning {{ background-color: #fef3c7; color: #92400e; }}
        .badge-danger {{ background-color: #fee2e2; color: #991b1b; }}
        .score-circle {{
            width: 32px;
            height: 32px;
            line-height: 32px;
            border-radius: 50%;
            margin: 0 auto;
            font-weight: bold;
            font-size: 13px;
        }}
        .footer {{
            text-align: center;
            color: var(--text-sub);
            font-size: 13px;
            margin-top: 30px;
        }}
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h1>🌐 网络 IP 质量检测评估报告</h1>
            <p>持续采样: <strong>{report.ping_count_per_target} 次 Ping / 目标</strong> &nbsp;|&nbsp; 节点总数: <strong>{report.target_count} 个</strong> &nbsp;|&nbsp; 测试耗时: <strong>{(report.end_time - report.start_time).total_seconds():.1f} 秒</strong></p>
            <p>检测时间: {report.start_time.strftime('%Y-%m-%d %H:%M:%S')} ~ {report.end_time.strftime('%H:%M:%S')}</p>
        </div>

        <div class="stats-grid">
            <div class="stat-card">
                <div class="stat-label">总测试节点</div>
                <div class="stat-value">{report.target_count}</div>
            </div>
            <div class="stat-card">
                <div class="stat-label">单节点采样轮次</div>
                <div class="stat-value">{report.ping_count_per_target} 次</div>
            </div>
            <div class="stat-card">
                <div class="stat-label">总探测发包量</div>
                <div class="stat-value">{report.target_count * report.ping_count_per_target} 次</div>
            </div>
            <div class="stat-card">
                <div class="stat-label">并发检测线程</div>
                <div class="stat-value">{report.concurrency}</div>
            </div>
        </div>

        <div class="card">
            <h3 style="margin-top:0; margin-bottom:15px;">📊 质量评估排行详细数据</h3>
            <table>
                <thead>
                    <tr>
                        <th style="text-align:center;">#</th>
                        <th>分组</th>
                        <th>IP 地址</th>
                        <th style="text-align:center;">得分</th>
                        <th style="text-align:center;">评级</th>
                        <th style="text-align:center;">丢包率</th>
                        <th style="text-align:right;">平均延迟</th>
                        <th style="text-align:right;">抖动(Jitter)</th>
                        <th style="text-align:right;">极值(Min/Max)</th>
                        <th>诊断建议</th>
                    </tr>
                </thead>
                <tbody>
                    {"".join(rows_html)}
                </tbody>
            </table>
        </div>

        <div class="footer">
            Generated by IP Quality Checker &bull; 遵循低耦合模块化架构设计
        </div>
    </div>
</body>
</html>
"""
        output_file.parent.mkdir(parents=True, exist_ok=True)
        output_file.write_text(html_content, encoding="utf-8")
        return output_file

    @staticmethod
    def generate_json_report(report: OverallReport, output_file: Path) -> Path:
        """导出 JSON 格式数据供自动化系统解析"""
        data = {
            "title": report.title,
            "start_time": report.start_time.isoformat(),
            "end_time": report.end_time.isoformat(),
            "target_count": report.target_count,
            "ping_count_per_target": report.ping_count_per_target,
            "concurrency": report.concurrency,
            "results": [
                {
                    "ip": s.target.ip,
                    "version": s.target.version,
                    "tag": s.target.tag,
                    "quality_score": s.quality_score,
                    "quality_grade": s.quality_grade,
                    "quality_comment": s.quality_comment,
                    "loss_rate": s.loss_rate,
                    "total_sent": s.total_sent,
                    "total_received": s.total_received,
                    "total_lost": s.total_lost,
                    "avg_rtt_ms": s.avg_rtt,
                    "min_rtt_ms": s.min_rtt,
                    "max_rtt_ms": s.max_rtt,
                    "median_rtt_ms": s.median_rtt,
                    "jitter_ms": s.jitter,
                }
                for s in sorted(report.results, key=lambda s: s.quality_score, reverse=True)
            ],
        }

        output_file.parent.mkdir(parents=True, exist_ok=True)
        output_file.write_text(json.dumps(data, ensure_ascii=False, indent=2), encoding="utf-8")
        return output_file

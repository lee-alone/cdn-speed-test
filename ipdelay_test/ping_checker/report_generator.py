"""
报告生成模块 (Report Generator)
负责将检测结果渲染输出为控制台彩色表格、Markdown 文档、HTML 可视化仪表盘及 JSON 数据。
"""

import html
import json
from datetime import datetime
from pathlib import Path
from string import Template
from typing import List

from .models import HostStatistics, OverallReport


"""模块级常量：HTML 报告的页面骨架、样式与 token 回落值。"""

# 找不到 design/tokens.css 时使用的最小 token 集（仅含报告样式用到的变量，亮色）。
# 正常情况下报告读取 design/tokens.css 并同时支持亮色与暗色。
_FALLBACK_TOKENS = """
:root {
    --canvas: #eef3f5; --surface: #ffffff; --surface-sunken: #f4f8f9;
    --line: #dfe7ec; --ink: #142231; --ink-2: #5d6b79; --ink-3: #616f7c;
    --accent-soft: #e3f3f0; --accent-strong: #075955;
    --mark: #0a8f88; --mark-track: #d7ecea;
    --good-soft: #e2f2e8; --on-good-soft: #1f6b33;
    --warn-soft: #faefd8; --on-warn-soft: #8a5e16;
    --danger-soft: #f8e4e4; --on-danger-soft: #9d3b3b;
    --neutral-soft: #eef2f4; --on-neutral-soft: #5d6b79;
    --font-sans: "Segoe UI", "PingFang SC", "Microsoft YaHei", system-ui, sans-serif;
    --font-mono: ui-monospace, Consolas, "Liberation Mono", monospace;
    --text-xs: .75rem; --text-sm: .8125rem; --text-base: .875rem; --text-md: 1rem; --text-xl: 1.625rem;
    --radius-lg: 14px; --radius-xl: 18px; --radius-pill: 999px;
    --shadow-card: 0 1px 2px rgba(26, 48, 62, .06), 0 8px 24px rgba(26, 48, 62, .06);
}
"""

_REPORT_STYLE = """
* { box-sizing: border-box; }
body {
    margin: 0;
    background: var(--canvas);
    color: var(--ink);
    font-family: var(--font-sans);
    font-size: var(--text-base);
    line-height: 1.5;
    -webkit-font-smoothing: antialiased;
}
.page { width: min(1200px, calc(100% - 40px)); margin: 0 auto; padding: 40px 0 64px; }
.page-head { margin-bottom: 20px; }
.page-head h1 { margin: 0; font-size: clamp(22px, 2.6vw, 30px); font-weight: 650; line-height: 1.2; letter-spacing: -.02em; }
.page-sub { margin: 6px 0 0; color: var(--ink-2); }

.metrics {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 1px;
    margin-bottom: 20px;
    overflow: hidden;
    border: 1px solid var(--line);
    border-radius: var(--radius-lg);
    background: var(--line);
}
.metric { min-width: 0; padding: 14px 16px; background: var(--surface); }
.metric-label { color: var(--ink-3); font-size: var(--text-xs); }
.metric-value { margin-top: 4px; font-size: var(--text-xl); font-weight: 600; letter-spacing: -.02em; }

.card { background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius-xl); box-shadow: var(--shadow-card); }
.card-head { padding: 18px 24px; border-bottom: 1px solid var(--line); }
.card-head h2 { margin: 0; font-size: var(--text-md); font-weight: 600; }
.card-desc { margin: 2px 0 0; color: var(--ink-2); font-size: var(--text-sm); }

.table-scroll { overflow-x: auto; }
.table { width: 100%; min-width: 960px; border-collapse: collapse; font-size: var(--text-sm); }
.table th, .table td { padding: 10px 12px; border-bottom: 1px solid var(--line); text-align: left; vertical-align: middle; white-space: nowrap; }
.table th { color: var(--ink-3); font-size: var(--text-xs); font-weight: 600; }
.table tbody tr:last-child > td { border-bottom: 0; }
.table tbody tr:hover > td { background: var(--surface-sunken); }

.numeric { text-align: right; font-variant-numeric: tabular-nums; }
.mono { font-family: var(--font-mono); }
.muted { color: var(--ink-2); }
.comment { max-width: 240px; color: var(--ink-2); white-space: normal; }

.badge { display: inline-block; padding: 2px 8px; border-radius: var(--radius-pill); font-size: var(--text-xs); font-weight: 600; white-space: nowrap; }
.badge-good { background: var(--good-soft); color: var(--on-good-soft); }
.badge-accent { background: var(--accent-soft); color: var(--accent-strong); }
.badge-warn { background: var(--warn-soft); color: var(--on-warn-soft); }
.badge-danger { background: var(--danger-soft); color: var(--on-danger-soft); }
.badge-neutral { background: var(--neutral-soft); color: var(--on-neutral-soft); }

.score { display: flex; align-items: center; justify-content: flex-end; gap: 10px; }
.meter { width: 72px; height: 6px; border-radius: var(--radius-pill); background: var(--mark-track); }
.meter-fill { height: 100%; border-radius: var(--radius-pill); background: var(--mark); }

.page-foot { margin-top: 20px; color: var(--ink-3); font-size: var(--text-xs); text-align: center; }

@media (max-width: 640px) {
    .page { width: calc(100% - 24px); padding-top: 20px; }
    .metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
"""

# 用 string.Template 而不是 f-string：内联的 CSS 含有大量花括号。
_HTML_TEMPLATE = Template("""<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light dark">
<title>$title</title>
<style>
$tokens
$style
</style>
</head>
<body>
<main class="page">
    <header class="page-head">
        <h1>$title</h1>
        <p class="page-sub">$meta</p>
    </header>

    <section class="metrics" aria-label="检测概览">
        <div class="metric"><div class="metric-label">检测节点</div><div class="metric-value">$targets</div></div>
        <div class="metric"><div class="metric-label">单节点采样轮次</div><div class="metric-value">$pings</div></div>
        <div class="metric"><div class="metric-label">总探测发包量</div><div class="metric-value">$probes</div></div>
        <div class="metric"><div class="metric-label">并发检测线程</div><div class="metric-value">$concurrency</div></div>
    </section>

    <section class="card">
        <div class="card-head">
            <h2>质量评估排行</h2>
            <p class="card-desc">按综合评分从高到低排列；评分条表示 0–100 的得分。</p>
        </div>
        <div class="table-scroll" role="region" aria-label="检测结果，可横向滚动" tabindex="0">
            <table class="table">
                <thead>
                    <tr>
                        <th scope="col" class="numeric">排名</th>
                        <th scope="col">分组</th>
                        <th scope="col">IP 地址</th>
                        <th scope="col" class="numeric">综合评分</th>
                        <th scope="col">评级</th>
                        <th scope="col" class="numeric">丢包率</th>
                        <th scope="col" class="numeric">平均延迟</th>
                        <th scope="col" class="numeric">抖动</th>
                        <th scope="col" class="numeric">最小 / 最大</th>
                        <th scope="col">诊断建议</th>
                    </tr>
                </thead>
                <tbody>
$rows
                </tbody>
            </table>
        </div>
    </section>

    <footer class="page-foot">由 IP Quality Checker 生成</footer>
</main>
<script>
// 打印时切到亮色，避免深色背景耗墨；打印结束后恢复原主题。
(function () {
    var root = document.documentElement;
    var saved = null;
    window.addEventListener('beforeprint', function () {
        saved = root.dataset.theme || null;
        root.dataset.theme = 'light';
    });
    window.addEventListener('afterprint', function () {
        if (saved) root.dataset.theme = saved;
        else delete root.dataset.theme;
    });
})();
</script>
</body>
</html>
""")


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
    def _load_design_tokens() -> str:
        """读取仓库根目录的 design/tokens.css，让报告与 Web 主界面共用同一套 token。

        单独拷贝 ipdelay_test 目录运行、找不到该文件时，回落到内置的最小 token 集。
        """
        tokens_path = Path(__file__).resolve().parents[2] / "design" / "tokens.css"
        try:
            return tokens_path.read_text(encoding="utf-8")
        except OSError:
            return _FALLBACK_TOKENS

    @staticmethod
    def generate_html_report(report: OverallReport, output_file: Path) -> Path:
        """生成 HTML 可视化报告，样式与 Web 主界面共用 design/tokens.css"""
        sorted_results = sorted(report.results, key=lambda s: s.quality_score, reverse=True)
        esc = html.escape

        rows_html = []
        for rank, s in enumerate(sorted_results, start=1):
            tag_str = esc(s.target.tag) if s.target.tag else "-"
            avg_str = f"{s.avg_rtt:.1f} ms" if s.avg_rtt is not None else "-"
            jitter_str = f"{s.jitter:.1f} ms" if s.jitter is not None else "-"
            min_max = f"{s.min_rtt or 0:.0f} / {s.max_rtt or 0:.0f} ms" if s.min_rtt is not None else "-"
            score = max(0, min(100, s.quality_score))

            if score >= 90:
                tone = "good"
            elif score >= 80:
                tone = "accent"
            elif score >= 60:
                tone = "warn"
            else:
                tone = "danger"

            rows_html.append(
                f'<tr><td class="numeric">{rank}</td>'
                f'<td><span class="badge badge-neutral">{tag_str}</span></td>'
                f'<td class="mono">{esc(s.target.ip)}</td>'
                f'<td class="numeric"><div class="score">'
                f'<div class="meter" aria-hidden="true"><div class="meter-fill" style="width:{score}%"></div></div>'
                f"<span>{score}</span></div></td>"
                f'<td><span class="badge badge-{tone}">{esc(s.quality_grade)}</span></td>'
                f'<td class="numeric">{s.loss_rate:.1f}%</td>'
                f'<td class="numeric">{avg_str}</td>'
                f'<td class="numeric">{jitter_str}</td>'
                f'<td class="numeric muted">{min_max}</td>'
                f'<td class="comment">{esc(s.quality_comment)}</td></tr>'
            )

        duration = (report.end_time - report.start_time).total_seconds()
        html_content = _HTML_TEMPLATE.substitute(
            title=esc(report.title),
            tokens=ReportGenerator._load_design_tokens(),
            style=_REPORT_STYLE,
            meta=esc(
                f"每个节点持续采样 {report.ping_count_per_target} 次 Ping · "
                f"耗时 {duration:.1f} 秒 · "
                f"检测时间 {report.start_time.strftime('%Y-%m-%d %H:%M:%S')} ~ {report.end_time.strftime('%H:%M:%S')}"
            ),
            targets=report.target_count,
            pings=report.ping_count_per_target,
            probes=report.target_count * report.ping_count_per_target,
            concurrency=report.concurrency,
            rows="".join(rows_html),
        )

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

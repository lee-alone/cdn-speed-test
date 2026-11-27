"""
统计与质量评估模块 (Statistics & Quality Calculator)
负责对探测样本进行数值统计（丢包率、延迟极值、均值、中位数、网络抖动），
并执行综合网络质量加权评分与分级。
"""

import statistics
from typing import List, Tuple

from .models import HostStatistics, PingSample, TargetHost


class StatsCalculator:
    """网络探测数据统计与质量评估器"""

    @staticmethod
    def calculate_host_statistics(
        target: TargetHost,
        samples: List[PingSample],
    ) -> HostStatistics:
        """
        根据原始探测样本计算各维度统计量及综合质量评级。
        """
        total_sent = len(samples)
        if total_sent == 0:
            return HostStatistics(
                target=target,
                total_sent=0,
                total_received=0,
                total_lost=0,
                loss_rate=100.0,
                min_rtt=None,
                max_rtt=None,
                avg_rtt=None,
                median_rtt=None,
                jitter=None,
                quality_grade="未知",
                quality_score=0,
                quality_comment="无测试样本数据",
                samples=[],
            )

        received_samples = [s for s in samples if s.success and s.rtt_ms is not None]
        total_received = len(received_samples)
        total_lost = total_sent - total_received
        loss_rate = round((total_lost / total_sent) * 100.0, 2)

        if total_received > 0:
            rtts = [s.rtt_ms for s in received_samples if s.rtt_ms is not None]
            min_rtt = round(min(rtts), 2)
            max_rtt = round(max(rtts), 2)
            avg_rtt = round(statistics.mean(rtts), 2)
            median_rtt = round(statistics.median(rtts), 2)
            # 使用总体标准差表示网络抖动 (Jitter)
            jitter = round(statistics.pstdev(rtts), 2) if len(rtts) > 1 else 0.0
        else:
            min_rtt = None
            max_rtt = None
            avg_rtt = None
            median_rtt = None
            jitter = None

        grade, score, comment = StatsCalculator._evaluate_quality(
            total_sent=total_sent,
            total_received=total_received,
            loss_rate=loss_rate,
            avg_rtt=avg_rtt,
            jitter=jitter,
        )

        return HostStatistics(
            target=target,
            total_sent=total_sent,
            total_received=total_received,
            total_lost=total_lost,
            loss_rate=loss_rate,
            min_rtt=min_rtt,
            max_rtt=max_rtt,
            avg_rtt=avg_rtt,
            median_rtt=median_rtt,
            jitter=jitter,
            quality_grade=grade,
            quality_score=score,
            quality_comment=comment,
            samples=samples,
        )

    @staticmethod
    def _evaluate_quality(
        total_sent: int,
        total_received: int,
        loss_rate: float,
        avg_rtt: float | None,
        jitter: float | None,
    ) -> Tuple[str, int, str]:
        """
        综合加权评分算法 (满分 100 分):
        - 丢包率扣分: 权重最高，每 1% 丢包扣除 2.5 分
        - 平均延迟扣分: 阶梯式扣分
        - 网络抖动扣分: 抖动过大显著扣分
        """
        if total_received == 0 or avg_rtt is None:
            return "不可用 (F)", 0, "节点完全无响应，100% 丢包"

        # 1. 丢包惩罚
        loss_penalty = loss_rate * 2.5

        # 2. 延迟惩罚
        if avg_rtt <= 50:
            rtt_penalty = 0.0
        elif avg_rtt <= 120:
            rtt_penalty = (avg_rtt - 50) * 0.15
        elif avg_rtt <= 250:
            rtt_penalty = 10.5 + (avg_rtt - 120) * 0.20
        else:
            rtt_penalty = 36.5 + min(30.0, (avg_rtt - 250) * 0.25)

        # 3. 抖动惩罚
        jitter_val = jitter if jitter is not None else 0.0
        if jitter_val <= 5:
            jitter_penalty = 0.0
        elif jitter_val <= 20:
            jitter_penalty = (jitter_val - 5) * 0.5
        else:
            jitter_penalty = 7.5 + min(20.0, (jitter_val - 20) * 0.8)

        total_penalty = loss_penalty + rtt_penalty + jitter_penalty
        score = max(0, min(100, round(100.0 - total_penalty)))

        # 根据分数与硬性指标定级
        if loss_rate == 0.0 and avg_rtt <= 80 and jitter_val <= 8 and score >= 90:
            return "优秀 (A+)", score, "延迟极低且极稳定，零丢包"
        elif loss_rate <= 2.0 and score >= 80:
            return "良好 (A)", score, "网络质量良好，线路表现稳定"
        elif loss_rate <= 10.0 and score >= 60:
            return "一般 (B)", score, "存在偶发轻微丢包或中等延迟抖动"
        elif loss_rate <= 30.0 and score >= 35:
            return "较差 (C)", score, "丢包率偏高或网络抖动剧烈"
        else:
            return "不可用 (F)", score, "高丢包率或无法建立稳定连接"

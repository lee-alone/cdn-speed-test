"""
数据模型定义模块 (Data Models)
定义检测目标、单次测试样本、统计分析结果等核心数据实体。
"""

from dataclasses import dataclass, field
from datetime import datetime
from typing import List, Optional


@dataclass(frozen=True)
class TargetHost:
    """待检测目标主机信息"""
    ip: str
    version: int  # 4 for IPv4, 6 for IPv6
    tag: Optional[str] = None  # 标签或分组标识，例如 'lax'
    raw_input: str = ""

    def display_name(self) -> str:
        """格式化显示名称"""
        if self.tag:
            return f"[{self.tag}] {self.ip}"
        return self.ip


@dataclass
class PingSample:
    """单次 Ping 探测结果样本"""
    seq: int
    success: bool
    rtt_ms: Optional[float] = None
    error_message: Optional[str] = None
    timestamp: datetime = field(default_factory=datetime.now)


@dataclass
class HostStatistics:
    """单个主机的完整测试统计分析结果"""
    target: TargetHost
    total_sent: int
    total_received: int
    total_lost: int
    loss_rate: float            # 丢包率百分比 (0.0 - 100.0)
    min_rtt: Optional[float]    # 最小延迟 (ms)
    max_rtt: Optional[float]    # 最大延迟 (ms)
    avg_rtt: Optional[float]    # 平均延迟 (ms)
    median_rtt: Optional[float] # 中位数延迟 (ms)
    jitter: Optional[float]     # 网络抖动/延迟标准差 (ms)
    quality_grade: str          # 评级: 极佳(A+), 良好(A), 一般(B), 较差(C), 不可用(F)
    quality_score: int          # 综合质量评分 (0 - 100)
    quality_comment: str        # 简要评语说明
    samples: List[PingSample] = field(default_factory=list)


@dataclass
class OverallReport:
    """全量检测报告汇总数据"""
    title: str
    start_time: datetime
    end_time: datetime
    target_count: int
    ping_count_per_target: int
    concurrency: int
    results: List[HostStatistics]

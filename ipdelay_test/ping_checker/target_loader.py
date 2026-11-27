"""
目标加载与解析模块 (Target Loader)
负责从文件中提取、验证 IPv4/IPv6 地址，并支持自动识别分组标签与注释。
"""

import ipaddress
import logging
from pathlib import Path
from typing import List, Optional

from .models import TargetHost

logger = logging.getLogger(__name__)


def parse_ip_string(text: str) -> Optional[ipaddress.IPv4Address | ipaddress.IPv6Address]:
    """
    尝试将字符串解析为 IPv4 或 IPv6 地址对象，解析失败返回 None。
    """
    cleaned = text.strip()
    try:
        return ipaddress.ip_address(cleaned)
    except ValueError:
        return None


def parse_targets_from_text(content: str) -> List[TargetHost]:
    """
    解析文本内容中的 IP 列表。
    特性支持：
    1. 自动过滤空行和 '#' 开头的注释行。
    2. 自动识别独立标签行 (如 'lax')，并将其作为后续 IP 的分组标签。
    3. 支持行内注释 (如 '1.1.1.1 # Cloudflare')。
    """
    targets: List[TargetHost] = []
    current_tag: Optional[str] = None

    for line_idx, raw_line in enumerate(content.splitlines(), start=1):
        line = raw_line.strip()
        if not line:
            continue

        # 过滤完全以 # 或 // 或 ; 开头的注释
        if line.startswith(("#", "//", ";")):
            continue

        # 分离行内注释
        comment_part = None
        for delimiter in ("#", "//", ";"):
            if delimiter in line:
                parts = line.split(delimiter, 1)
                line = parts[0].strip()
                comment_part = parts[1].strip()
                break

        if not line:
            continue

        # 尝试解析为 IP 地址
        ip_obj = parse_ip_string(line)
        if ip_obj is not None:
            # 优先使用行内注释作为标签，否则使用当前上下文标签
            tag = comment_part if comment_part else current_tag
            targets.append(
                TargetHost(
                    ip=str(ip_obj),
                    version=ip_obj.version,
                    tag=tag,
                    raw_input=raw_line.strip(),
                )
            )
        else:
            # 不是合法 IP，如果符合标识符规范（例如 'lax', '[HK-01]' 等），视作分组标签
            tag_candidate = line.strip("[]() :")
            if tag_candidate and len(tag_candidate) <= 32 and " " not in tag_candidate:
                current_tag = tag_candidate
                logger.info(f"第 {line_idx} 行识别为分组标签: '{current_tag}'")
            else:
                logger.warning(f"第 {line_idx} 行不是合法的 IP 地址且不是标准标签，已跳过: '{line}'")

    return targets


def load_targets_from_file(file_path: Path) -> List[TargetHost]:
    """
    从指定文件读取并解析目标 IP 列表。
    """
    path = Path(file_path)
    if not path.exists():
        raise FileNotFoundError(f"IP 列表文件不存在: {path.resolve()}")

    # 尝试 utf-8，若失败则回退到 gbk
    try:
        content = path.read_text(encoding="utf-8")
    except UnicodeDecodeError:
        content = path.read_text(encoding="gbk", errors="ignore")

    targets = parse_targets_from_text(content)
    if not targets:
        raise ValueError(f"文件 {path} 中未找到任何有效的 IPv4 或 IPv6 地址")

    return targets

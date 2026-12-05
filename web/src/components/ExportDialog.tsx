import { useRef, useState } from 'react';
import { useFocusTrap } from '../hooks/useFocusTrap';
import type { ExportFormat, SortKey, SortOrder } from '../types';

interface ExportDialogProps {
    sort: SortKey;
    order: SortOrder;
    qualifiedOnly: boolean;
    onClose: () => void;
    onExport: (format: ExportFormat, sort: SortKey, order: SortOrder) => void;
}

const FORMAT_OPTIONS: { value: ExportFormat; label: string }[] = [
    { value: 'csv', label: 'CSV' },
    { value: 'json', label: 'JSON' },
    { value: 'txt', label: '文本' },
];

const SORT_OPTIONS: { value: SortKey; label: string }[] = [
    { value: 'stability', label: '综合稳定性' },
    { value: 'latency', label: '延迟' },
    { value: 'loss', label: '丢包率' },
    { value: 'speed', label: '下载速度' },
    { value: 'datacenter', label: '数据中心' },
];

// 导出对话框：默认沿用当前表格的排序与筛选。
export function ExportDialog({ sort: initialSort, order: initialOrder, qualifiedOnly, onClose, onExport }: ExportDialogProps) {
    const ref = useRef<HTMLDivElement>(null);
    const [format, setFormat] = useState<ExportFormat>('csv');
    const [sort, setSort] = useState<SortKey>(initialSort);
    const [ascending, setAscending] = useState(initialOrder === 'asc');
    useFocusTrap(ref, onClose);

    return (
        <div className="overlay" onMouseDown={(event) => event.target === event.currentTarget && onClose()}>
            <div ref={ref} className="dialog" role="dialog" aria-modal="true" aria-labelledby="export-title">
                <div className="dialog-head">
                    <h2 className="dialog-title" id="export-title">
                        导出测试结果
                    </h2>
                    <button type="button" className="icon-button" onClick={onClose} aria-label="关闭">
                        ×
                    </button>
                </div>
                <div className="dialog-body">
                    <div className="field">
                        <label htmlFor="export-format">文件格式</label>
                        <select
                            id="export-format"
                            className="control"
                            value={format}
                            onChange={(event) => setFormat(event.target.value as ExportFormat)}
                            autoFocus
                        >
                            {FORMAT_OPTIONS.map((option) => (
                                <option key={option.value} value={option.value}>
                                    {option.label}
                                </option>
                            ))}
                        </select>
                    </div>
                    <div className="field">
                        <label htmlFor="export-sort">排序方式</label>
                        <select id="export-sort" className="control" value={sort} onChange={(event) => setSort(event.target.value as SortKey)}>
                            {SORT_OPTIONS.map((option) => (
                                <option key={option.value} value={option.value}>
                                    {option.label}
                                </option>
                            ))}
                        </select>
                    </div>
                    <label className="check">
                        <input type="checkbox" checked={ascending} onChange={(event) => setAscending(event.target.checked)} />
                        反向排列
                    </label>
                    <p className="hint">{qualifiedOnly ? '当前只导出优选节点。' : '当前导出全部节点。'}</p>
                </div>
                <div className="dialog-foot">
                    <button type="button" className="btn btn-ghost" onClick={onClose}>
                        取消
                    </button>
                    <button type="button" className="btn btn-primary" onClick={() => onExport(format, sort, ascending ? 'asc' : 'desc')}>
                        导出文件
                    </button>
                </div>
            </div>
        </div>
    );
}

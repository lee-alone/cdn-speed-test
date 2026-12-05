interface ActionBarProps {
    running: boolean;
    canDownload: boolean;
    downloadCount: number;
    updating: boolean;
    onStart: () => void;
    onDownload: () => void;
    onStop: () => void;
    onUpdate: () => void;
    onExport: () => void;
    onClear: () => void;
}

// 操作区：左侧是测试流程的主操作，右侧是数据与结果的辅助操作。
export function ActionBar({
    running,
    canDownload,
    downloadCount,
    updating,
    onStart,
    onDownload,
    onStop,
    onUpdate,
    onExport,
    onClear,
}: ActionBarProps) {
    return (
        <section className="action-bar" aria-label="测试操作">
            <div className="action-group">
                <button type="button" className="btn btn-primary" onClick={onStart} disabled={running}>
                    开始 Ping 优选
                </button>
                {canDownload && (
                    <button type="button" className="btn btn-primary" onClick={onDownload}>
                        开始下载测速（{downloadCount} 个）
                    </button>
                )}
                <button type="button" className="btn btn-danger" onClick={onStop} disabled={!running}>
                    停止
                </button>
            </div>
            <div className="action-group">
                <button type="button" className="btn btn-ghost" onClick={onUpdate} disabled={updating}>
                    {updating ? '更新中…' : '更新数据'}
                </button>
                <button type="button" className="btn btn-ghost" onClick={onExport}>
                    导出结果
                </button>
                <button type="button" className="btn btn-ghost" onClick={onClear} disabled={running}>
                    清空结果
                </button>
            </div>
        </section>
    );
}

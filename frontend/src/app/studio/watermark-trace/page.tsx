"use client";

import * as React from "react";
import { FileSearch, Upload } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { StudioShell } from "@/components/studio/studio-shell";
import { api, ApiError, isAbortError } from "@/lib/api/client";
import type { WatermarkTraceResponse } from "@/lib/api/types";
import { formatBytes, formatDateTime, formatPercent } from "@/lib/format";
import { cn } from "@/lib/utils";

function MetricBox({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex flex-col gap-1 rounded-md border bg-background p-3">
      <span className="text-[11px] text-muted-foreground">{label}</span>
      <span className={cn("text-sm font-medium tabular-nums", mono && "font-mono")}>{value}</span>
    </div>
  );
}

export default function WatermarkTracePage() {
  const [dragging, setDragging] = React.useState(false);
  const [file, setFile] = React.useState<File | null>(null);
  const [previewUrl, setPreviewUrl] = React.useState<string | null>(null);
  const [extracting, setExtracting] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [result, setResult] = React.useState<WatermarkTraceResponse | null>(null);
  const inputRef = React.useRef<HTMLInputElement>(null);
  const extractAbortRef = React.useRef<AbortController | null>(null);

  React.useEffect(() => {
    return () => {
      extractAbortRef.current?.abort();
      if (previewUrl) URL.revokeObjectURL(previewUrl);
    };
  }, [previewUrl]);

  const selectFile = async (selected: File) => {
    extractAbortRef.current?.abort();
    const controller = new AbortController();
    extractAbortRef.current = controller;
    if (previewUrl) URL.revokeObjectURL(previewUrl);
    setFile(selected);
    setPreviewUrl(URL.createObjectURL(selected));
    setResult(null);
    setError(null);
    setExtracting(true);
    try {
      const trace = await api.extractWatermark(selected, controller.signal);
      if (!controller.signal.aborted) setResult(trace);
    } catch (err) {
      if (isAbortError(err)) return;
      setError(err instanceof ApiError ? err.message : "盲水印提取失败。");
    } finally {
      if (extractAbortRef.current === controller) {
        setExtracting(false);
      }
    }
  };

  const handleDrop = (event: React.DragEvent) => {
    event.preventDefault();
    setDragging(false);
    const dropped = event.dataTransfer.files?.[0];
    if (dropped) void selectFile(dropped);
  };

  return (
    <StudioShell>
      <main className="mx-auto flex w-full max-w-[1280px] flex-1 flex-col gap-6 px-4 py-6 sm:px-6">
        <header>
          <h1 className="text-xl font-semibold tracking-tight">盲水印提取与溯源控制台</h1>
          <p className="mt-1 text-xs text-muted-foreground">
            上传疑似外泄的压缩照片或截图，执行 DWT-DCT 盲水印提取并匹配历史分享链接与访问记录。
          </p>
        </header>

        <div
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={handleDrop}
          className={cn(
            "flex flex-col items-center justify-center gap-3 rounded-lg border border-dashed bg-card px-6 py-10 text-center transition-colors",
            dragging && "border-primary bg-accent/50",
          )}
        >
          <FileSearch className="size-7 text-muted-foreground" />
          <div className="text-sm">将待溯源图片拖放到此处，或点击选择文件</div>
          <div className="text-xs text-muted-foreground">支持 JPG、PNG、WebP、AVIF、截图副本</div>
          <Button
            variant="outline"
            size="sm"
            disabled={extracting}
            onClick={() => inputRef.current?.click()}
          >
            <Upload className="size-4" />
            {extracting ? "提取分析中" : "选择图片"}
          </Button>
          <input
            ref={inputRef}
            type="file"
            accept="image/*"
            className="hidden"
            onChange={(e) => {
              const selected = e.target.files?.[0];
              if (selected) void selectFile(selected);
              e.target.value = "";
            }}
          />
        </div>

        {error && <Alert>{error}</Alert>}

        {(file || result) && (
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-[300px_1fr]">
            <Card className="h-fit gap-3 py-4">
              <CardHeader>
                <CardTitle className="text-sm">待检样本</CardTitle>
                <CardDescription className="truncate text-xs">
                  {file?.name ?? "-"}
                </CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-2">
                {previewUrl && (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img
                    src={previewUrl}
                    alt="待检样本预览"
                    className="aspect-[4/3] w-full rounded-md border bg-background object-contain"
                  />
                )}
                {file && (
                  <div className="flex items-center justify-between text-xs text-muted-foreground tabular-nums">
                    <span>{file.type || "image"}</span>
                    <span>{formatBytes(file.size)}</span>
                  </div>
                )}
              </CardContent>
            </Card>

            <div className="flex flex-col gap-6">
              {extracting && <Alert>正在执行盲水印频域提取与纠错解码。</Alert>}

              {result && (
                <>
                  <Card className="gap-4 py-4">
                    <CardHeader>
                      <div className="flex items-center justify-between gap-2">
                        <CardTitle className="text-sm">提取结果</CardTitle>
                        <Badge variant={result.found ? "default" : "outline"}>
                          {result.found ? "命中盲水印" : "未检出水印"}
                        </Badge>
                      </div>
                      <CardDescription className="text-xs">
                        {result.found
                          ? `解码识别到分享编码 ${result.share_code ?? "-"}。`
                          : "未在当前图像中恢复出有效 Reed-Solomon 校验载荷。"}
                      </CardDescription>
                    </CardHeader>
                    <CardContent className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                      <MetricBox label="分享编码" value={result.share_code ?? "-"} mono />
                      <MetricBox label="置信度" value={formatPercent(result.confidence)} />
                      <MetricBox label="提取方法" value={result.method || "-"} mono />
                      <MetricBox label="纠错符号数" value={String(result.corrected_symbols)} />
                      <MetricBox
                        label="缩放系数"
                        value={result.scale !== undefined ? result.scale.toFixed(3) : "-"}
                      />
                      <MetricBox
                        label="偏移 X"
                        value={result.offset_x !== undefined ? `${result.offset_x} px` : "-"}
                      />
                      <MetricBox
                        label="偏移 Y"
                        value={result.offset_y !== undefined ? `${result.offset_y} px` : "-"}
                      />
                      <MetricBox label="命中状态" value={result.found ? "TRUE" : "FALSE"} mono />
                    </CardContent>
                  </Card>

                  {result.share_link && (
                    <Card className="gap-4 py-4">
                      <CardHeader>
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div>
                            <CardTitle className="text-sm">{result.share_link.title}</CardTitle>
                            <CardDescription className="mt-1 text-xs">
                              编码 <span className="font-mono">{result.share_link.share_code}</span>
                              {result.share_link.remark ? ` · 备注：${result.share_link.remark}` : ""}
                            </CardDescription>
                          </div>
                          <Badge variant={result.share_link.is_revoked ? "outline" : "default"}>
                            {result.share_link.is_revoked ? "已撤销" : "有效"}
                          </Badge>
                        </div>
                      </CardHeader>
                      <CardContent className="flex flex-col gap-3 text-xs">
                        <div className="flex flex-wrap gap-1.5">
                          <Badge variant="outline">{result.share_link.source_type}</Badge>
                          <Badge variant="outline">
                            {result.share_link.has_password ? "需密码" : "免密"}
                          </Badge>
                          <Badge variant="outline">
                            {result.share_link.enable_visible_watermark ? "明水印开" : "明水印关"}
                          </Badge>
                          <Badge variant="outline">
                            {result.share_link.enable_blind_watermark ? "盲水印开" : "盲水印关"}
                          </Badge>
                          <Badge variant="outline">
                            {result.share_link.allow_original ? "允许原片" : "压缩预览"}
                          </Badge>
                          <Badge variant="outline">
                            {result.share_link.allow_download ? "允许下载" : "仅限浏览"}
                          </Badge>
                        </div>
                        <div className="grid grid-cols-1 gap-2 text-muted-foreground sm:grid-cols-2 tabular-nums">
                          {result.share_link.folder_path && (
                            <div>来源目录：{result.share_link.folder_path}</div>
                          )}
                          {result.share_link.album_title && (
                            <div>来源相册：{result.share_link.album_title}</div>
                          )}
                          <div>创建时间：{formatDateTime(result.share_link.created_at)}</div>
                          <div>
                            访问统计：{result.share_link.view_count}
                            {result.share_link.max_views ? ` / ${result.share_link.max_views}` : ""}
                          </div>
                        </div>
                      </CardContent>
                    </Card>
                  )}

                  {result.access_logs && (
                    <div className="flex flex-col gap-3">
                      <Separator />
                      <div className="flex items-center justify-between">
                        <h2 className="text-sm font-medium">关联访问日志</h2>
                        <span className="text-xs tabular-nums text-muted-foreground">
                          共 {result.access_logs.length} 条
                        </span>
                      </div>
                      <div className="rounded-lg border">
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>动作</TableHead>
                              <TableHead>IP 地址</TableHead>
                              <TableHead>资产 ID</TableHead>
                              <TableHead>User-Agent</TableHead>
                              <TableHead>时间</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {result.access_logs.length === 0 ? (
                              <TableRow>
                                <TableCell colSpan={5} className="py-8 text-center text-xs text-muted-foreground">
                                  暂无访问日志。
                                </TableCell>
                              </TableRow>
                            ) : (
                              result.access_logs.map((log) => (
                                <TableRow key={log.id} className="text-xs">
                                  <TableCell>{log.action}</TableCell>
                                  <TableCell className="font-mono tabular-nums">{log.ip_address}</TableCell>
                                  <TableCell className="font-mono text-[11px] text-muted-foreground">
                                    {log.asset_id ?? "-"}
                                  </TableCell>
                                  <TableCell className="max-w-xs truncate text-muted-foreground">
                                    {log.user_agent}
                                  </TableCell>
                                  <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">
                                    {formatDateTime(log.created_at)}
                                  </TableCell>
                                </TableRow>
                              ))
                            )}
                          </TableBody>
                        </Table>
                      </div>
                    </div>
                  )}
                </>
              )}
            </div>
          </div>
        )}
      </main>
    </StudioShell>
  );
}

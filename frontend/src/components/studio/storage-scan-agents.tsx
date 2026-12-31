"use client";

import * as React from "react";
import { Copy, KeyRound, Plus, RefreshCw, ScanSearch, Trash2 } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { api, ApiError } from "@/lib/api/client";
import type {
  AgentNode,
  AgentToken,
  StorageEndpoint,
  StorageScanJob,
} from "@/lib/api/types";
import { formatDateTime } from "@/lib/format";

function scanBadgeVariant(status: string): "healthy" | "syncing" | "anomaly" | "outline" {
  if (status === "COMPLETED") return "healthy";
  if (status === "RUNNING" || status === "PENDING") return "syncing";
  if (status === "FAILED") return "anomaly";
  return "outline";
}

export function StorageScanAgentsSection({
  endpoints,
  scanTarget,
  onClearScanTarget,
  onNotice,
  onError,
}: {
  endpoints: StorageEndpoint[];
  scanTarget: StorageEndpoint | null;
  onClearScanTarget: () => void;
  onNotice: (msg: string | null) => void;
  onError: (msg: string | null) => void;
}) {
  const [scanJobs, setScanJobs] = React.useState<StorageScanJob[]>([]);
  const [agents, setAgents] = React.useState<AgentNode[]>([]);
  const [tokens, setTokens] = React.useState<AgentToken[]>([]);
  const [issuedPlaintext, setIssuedPlaintext] = React.useState<string | null>(null);
  const [newTokenName, setNewTokenName] = React.useState("");
  const [tokenDialogOpen, setTokenDialogOpen] = React.useState(false);
  const [revokeTarget, setRevokeTarget] = React.useState<AgentToken | null>(null);

  // Scan dialog form
  const [prefix, setPrefix] = React.useState("");
  const [uploadSource, setUploadSource] = React.useState("");
  const [flattenDirs, setFlattenDirs] = React.useState(true);
  const [triggerRep, setTriggerRep] = React.useState(true);
  const [offloadCompute, setOffloadCompute] = React.useState(false);
  const [minAgeSeconds, setMinAgeSeconds] = React.useState("15");
  const [scanning, setScanning] = React.useState(false);

  const loadData = React.useCallback(async () => {
    try {
      const [jobsRes, agentsRes, tokensRes] = await Promise.all([
        api.listStorageScanJobs(),
        api.listAgents(),
        api.listAgentTokens(),
      ]);
      setScanJobs(jobsRes);
      setAgents(agentsRes);
      setTokens(tokensRes);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) return;
      onError(err instanceof ApiError ? err.message : "加载扫描与节点状态失败。");
    }
  }, [onError]);

  React.useEffect(() => {
    void loadData();
  }, [loadData]);

  const hasRunningScan = scanJobs.some((j) => j.status === "RUNNING" || j.status === "PENDING");
  React.useEffect(() => {
    if (!hasRunningScan) return;
    const t = setInterval(() => void loadData(), 3000);
    return () => clearInterval(t);
  }, [hasRunningScan, loadData]);

  const handleStartScan = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!scanTarget) return;
    setScanning(true);
    onError(null);
    onNotice(null);
    try {
      await api.triggerStorageScan(scanTarget.id, {
        prefix: prefix.trim(),
        upload_source: uploadSource.trim(),
        flatten_camera_dirs: flattenDirs,
        trigger_replication: triggerRep,
        offload_compute: offloadCompute,
        min_age_seconds: Math.max(0, Number(minAgeSeconds) || 0),
      });
      onNotice(`已启动存储端点 ${scanTarget.name} 的原位增量扫描。`);
      onClearScanTarget();
      setPrefix("");
      await loadData();
    } catch (err) {
      onError(err instanceof ApiError ? err.message : "启动存储扫描失败。");
    } finally {
      setScanning(false);
    }
  };

  const handleIssueToken = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newTokenName.trim()) {
      onError("请输入节点令牌名称。");
      return;
    }
    onError(null);
    try {
      const issued = await api.createAgentToken(newTokenName.trim());
      setIssuedPlaintext(issued.plaintext);
      setNewTokenName("");
      await loadData();
    } catch (err) {
      onError(err instanceof ApiError ? err.message : "签发节点令牌失败。");
    }
  };

  const handleRevoke = async (id: string) => {
    try {
      await api.revokeAgentToken(id);
      setRevokeTarget(null);
      onNotice("已吊销该节点令牌。");
      await loadData();
    } catch (err) {
      onError(err instanceof ApiError ? err.message : "吊销令牌失败。");
    }
  };

  const copyText = (text: string) => {
    void navigator.clipboard?.writeText(text);
    onNotice("已复制到剪贴板。");
  };

  const origin = typeof window !== "undefined" ? window.location.origin : "http://localhost:8080";

  return (
    <>
      <Separator />

      {/* In-place Storage Scan Jobs */}
      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-sm font-medium">原位扫描同步任务</h2>
            <p className="text-xs text-muted-foreground">
              直接扫描存储池内新放入的照片、Live Photo 与视频，原位纳管并可选异步多副本分发或卸载缩略图计算至 Agent。
            </p>
          </div>
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => void loadData()}>
              <RefreshCw className="size-3.5" />
              刷新
            </Button>
          </div>
        </div>
        <div className="overflow-x-auto rounded-lg border bg-card">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>端点</TableHead>
                <TableHead>子路径</TableHead>
                <TableHead>状态</TableHead>
                <TableHead className="text-right">扫描</TableHead>
                <TableHead className="text-right">跳过</TableHead>
                <TableHead className="text-right">纳管</TableHead>
                <TableHead className="text-right">实况配对</TableHead>
                <TableHead className="text-right">待计算队列</TableHead>
                <TableHead>创建时间</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {scanJobs.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={9} className="text-center text-xs text-muted-foreground">
                    暂无原位扫描记录。在上方存储端点卡片中点击「原位扫描」即可启动。
                  </TableCell>
                </TableRow>
              ) : (
                scanJobs.map((j) => (
                  <TableRow key={j.id}>
                    <TableCell className="text-xs font-medium">{j.endpoint_name || j.endpoint_id}</TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">{j.prefix || "/"}</TableCell>
                    <TableCell>
                      <Badge variant={scanBadgeVariant(j.status)}>{j.status}</Badge>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{j.scanned_objects}</TableCell>
                    <TableCell className="text-right tabular-nums">{j.skipped_existing}</TableCell>
                    <TableCell className="text-right tabular-nums">{j.adopted_assets}</TableCell>
                    <TableCell className="text-right tabular-nums">{j.paired_live_photos}</TableCell>
                    <TableCell className="text-right tabular-nums">{j.queued_derivatives}</TableCell>
                    <TableCell className="text-xs tabular-nums text-muted-foreground">{formatDateTime(j.created_at)}</TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>
      </section>

      <Separator />

      {/* Direct-Storage Agents & Machine Tokens */}
      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-sm font-medium">直连采集与算力节点 (halideark-agent)</h2>
            <p className="text-xs text-muted-foreground">
              Agent 直接读取存储端点配置并将原片直传至 Local / S3 / AList，同时在本地完成缩略图与视频封面压缩以减轻主站负担。
            </p>
          </div>
          <Button
            size="sm"
            onClick={() => {
              setIssuedPlaintext(null);
              setTokenDialogOpen(true);
            }}
          >
            <KeyRound className="size-3.5" />
            签发节点令牌
          </Button>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {agents.length === 0 ? (
            <Alert className="md:col-span-2">
              暂无在线或历史节点上报心跳。签发令牌后在 NAS 或采集服务器上运行 halideark-agent 即可接入。
            </Alert>
          ) : (
            agents.map((node) => (
              <Card key={node.id} className="gap-2 py-4">
                <CardHeader>
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <CardTitle className="truncate text-sm">{node.name}</CardTitle>
                      <CardDescription className="text-xs tabular-nums">
                        {node.hostname || "unknown"} · v{node.version || "1.0.0"} · {node.last_ip || "-"}
                      </CardDescription>
                    </div>
                    <Badge variant={node.status === "ONLINE" ? "healthy" : "outline"}>{node.status}</Badge>
                  </div>
                </CardHeader>
                <CardContent className="flex flex-col gap-1.5 text-xs text-muted-foreground">
                  <div className="flex items-center justify-between tabular-nums">
                    <span>已处理 {node.processed_count}</span>
                    <span>失败 {node.error_count}</span>
                  </div>
                  <div className="truncate">当前状态：{node.current_task || "idle"}</div>
                  <div className="tabular-nums">最近心跳：{formatDateTime(node.last_heartbeat_at)}</div>
                </CardContent>
              </Card>
            ))
          )}
        </div>

        <div className="overflow-x-auto rounded-lg border bg-card">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>令牌名称</TableHead>
                <TableHead>前缀</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>最近使用</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {tokens.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={5} className="text-center text-xs text-muted-foreground">
                    尚未签发任何 Agent 令牌。
                  </TableCell>
                </TableRow>
              ) : (
                tokens.map((tok) => (
                  <TableRow key={tok.id}>
                    <TableCell className="text-xs font-medium">{tok.name}</TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">{tok.token_prefix}...</TableCell>
                    <TableCell>
                      <Badge variant={tok.is_revoked ? "outline" : "default"}>
                        {tok.is_revoked ? "已吊销" : "有效"}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-xs tabular-nums text-muted-foreground">
                      {formatDateTime(tok.last_used_at)}
                    </TableCell>
                    <TableCell className="text-right">
                      {!tok.is_revoked && (
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="size-7"
                          aria-label="吊销令牌"
                          onClick={() => setRevokeTarget(tok)}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>
      </section>

      {/* In-place Scan Dialog */}
      <Dialog open={scanTarget !== null} onOpenChange={(open) => !open && onClearScanTarget()}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <ScanSearch className="size-4" />
              原位扫描同步
            </DialogTitle>
            <DialogDescription>
              目标端点：{scanTarget?.name}（{endpoints.find((e) => e.id === scanTarget?.id)?.driver_type}）。不会移动或重写已有原文件。
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleStartScan} className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="scan-prefix" className="text-xs">子目录前缀（留空扫描根目录）</Label>
              <Input
                id="scan-prefix"
                value={prefix}
                onChange={(e) => setPrefix(e.target.value)}
                placeholder="2026川西"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="scan-source" className="text-xs">上传源标签（可选）</Label>
              <Input
                id="scan-source"
                value={uploadSource}
                onChange={(e) => setUploadSource(e.target.value)}
                placeholder="NAS SMB 直拷"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="scan-age" className="text-xs">写入静默期（秒，防止读到拷贝中文件）</Label>
              <Input
                id="scan-age"
                type="number"
                className="tabular-nums"
                value={minAgeSeconds}
                onChange={(e) => setMinAgeSeconds(e.target.value)}
              />
            </div>
            <div className="flex items-center justify-between">
              <Label htmlFor="scan-flatten" className="text-xs font-normal">自动折叠相机空壳目录</Label>
              <Switch id="scan-flatten" checked={flattenDirs} onCheckedChange={setFlattenDirs} />
            </div>
            <div className="flex items-center justify-between">
              <Label htmlFor="scan-rep" className="text-xs font-normal">自动异步备份至默认策略对端池</Label>
              <Switch id="scan-rep" checked={triggerRep} onCheckedChange={setTriggerRep} />
            </div>
            <div className="flex items-center justify-between">
              <Label htmlFor="scan-offload" className="text-xs font-normal">卸载缩略图计算至远程 Agent</Label>
              <Switch id="scan-offload" checked={offloadCompute} onCheckedChange={setOffloadCompute} />
            </div>
            <DialogFooter className="pt-2">
              <Button type="button" variant="outline" onClick={onClearScanTarget}>取消</Button>
              <Button type="submit" disabled={scanning}>
                {scanning ? "启动中" : "开始扫描"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Agent Token Dialog */}
      <Dialog open={tokenDialogOpen} onOpenChange={setTokenDialogOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>签发 Agent 机器令牌</DialogTitle>
            <DialogDescription>明文令牌仅在创建时展示一次，请妥善保存。</DialogDescription>
          </DialogHeader>
          {issuedPlaintext ? (
            <div className="flex flex-col gap-3">
              <div className="flex items-center gap-2 rounded-md border bg-background p-2.5 font-mono text-xs break-all">
                <span className="flex-1">{issuedPlaintext}</span>
                <Button variant="outline" size="icon-sm" onClick={() => copyText(issuedPlaintext)}>
                  <Copy className="size-3.5" />
                </Button>
              </div>
              <div className="flex flex-col gap-1.5 text-xs text-muted-foreground">
                <div>一次性直传文件夹：</div>
                <div className="rounded-md border bg-background p-2 font-mono text-[11px] break-all">
                  halideark-agent push --server {origin} --token {issuedPlaintext} /path/to/folder
                </div>
                <div>常驻监听与算力卸载节点：</div>
                <div className="rounded-md border bg-background p-2 font-mono text-[11px] break-all">
                  halideark-agent daemon --server {origin} --token {issuedPlaintext} --watch-dir /mnt/incoming
                </div>
              </div>
              <DialogFooter>
                <Button onClick={() => setTokenDialogOpen(false)}>完成</Button>
              </DialogFooter>
            </div>
          ) : (
            <form onSubmit={handleIssueToken} className="flex flex-col gap-3">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="agent-token-name" className="text-xs">节点名称</Label>
                <Input
                  id="agent-token-name"
                  value={newTokenName}
                  onChange={(e) => setNewTokenName(e.target.value)}
                  placeholder="nas-ingest-01"
                />
              </div>
              <DialogFooter>
                <Button type="button" variant="outline" onClick={() => setTokenDialogOpen(false)}>取消</Button>
                <Button type="submit">
                  <Plus className="size-3.5" />
                  生成令牌
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
      <ConfirmDialog
        open={!!revokeTarget}
        onOpenChange={(next) => !next && setRevokeTarget(null)}
        title="吊销节点令牌"
        description={`确认吊销 Agent 令牌「${revokeTarget?.name ?? ""}」？使用该令牌的节点将立即失去连接权限。`}
        confirmLabel="确认吊销"
        onConfirm={() => (revokeTarget ? handleRevoke(revokeTarget.id) : undefined)}
      />
    </>
  );
}

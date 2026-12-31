"use client";

import * as React from "react";
import {
  Activity,
  Pencil,
  Plus,
  RefreshCw,
  ScanSearch,
  ShieldAlert,
  Trash2,
  Wrench,
} from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
import {
  endpointStatusBadgeVariant,
  replicaBadgeVariant,
  scrubStatusBadgeVariant,
  StudioShell,
} from "@/components/studio/studio-shell";
import { StorageScanAgentsSection } from "@/components/studio/storage-scan-agents";
import { api, ApiError } from "@/lib/api/client";
import type {
  AssetReplica,
  EndpointType,
  ScrubJob,
  StorageEndpoint,
  StoragePolicy,
  StorageTestResult,
} from "@/lib/api/types";
import { formatBytes, formatDateTime, formatPercent } from "@/lib/format";

interface EndpointFormState {
  id: string | null;
  name: string;
  driver_type: EndpointType;
  is_public_edge: boolean;
  is_default_write: boolean;
  is_enabled: boolean;
  read_priority: number;
  // local
  local_root_path: string;
  // s3
  s3_endpoint: string;
  s3_region: string;
  s3_bucket: string;
  s3_access_key_id: string;
  s3_secret_access_key: string;
  s3_prefix: string;
  s3_public_base_url: string;
  s3_force_path_style: boolean;
  // alist
  alist_base_url: string;
  alist_token: string;
  alist_username: string;
  alist_password: string;
  alist_root_path: string;
}

const EMPTY_EP: EndpointFormState = {
  id: null,
  name: "",
  driver_type: "local",
  is_public_edge: false,
  is_default_write: false,
  is_enabled: true,
  read_priority: 100,
  local_root_path: "",
  s3_endpoint: "",
  s3_region: "auto",
  s3_bucket: "",
  s3_access_key_id: "",
  s3_secret_access_key: "",
  s3_prefix: "",
  s3_public_base_url: "",
  s3_force_path_style: false,
  alist_base_url: "",
  alist_token: "",
  alist_username: "",
  alist_password: "",
  alist_root_path: "/",
};

function strOf(cfg: Record<string, unknown>, key: string): string {
  const val = cfg[key];
  return typeof val === "string" ? val : "";
}

function boolOf(cfg: Record<string, unknown>, key: string): boolean {
  return cfg[key] === true;
}

function endpointToForm(ep: StorageEndpoint): EndpointFormState {
  const cfg = ep.config ?? {};
  return {
    id: ep.id,
    name: ep.name,
    driver_type: ep.driver_type,
    is_public_edge: ep.is_public_edge,
    is_default_write: ep.is_default_write,
    is_enabled: ep.is_enabled,
    read_priority: ep.read_priority,
    local_root_path: strOf(cfg, "root_path"),
    s3_endpoint: strOf(cfg, "endpoint"),
    s3_region: strOf(cfg, "region") || "auto",
    s3_bucket: strOf(cfg, "bucket"),
    s3_access_key_id: strOf(cfg, "access_key_id"),
    s3_secret_access_key: strOf(cfg, "secret_access_key"),
    s3_prefix: strOf(cfg, "prefix"),
    s3_public_base_url: strOf(cfg, "public_cdn_url") || strOf(cfg, "public_base_url"),
    s3_force_path_style: boolOf(cfg, "use_path_style") || boolOf(cfg, "force_path_style"),
    alist_base_url: strOf(cfg, "base_url"),
    alist_token: strOf(cfg, "token"),
    alist_username: strOf(cfg, "username"),
    alist_password: strOf(cfg, "password"),
    alist_root_path: strOf(cfg, "root_path") || "/",
  };
}

function buildConfig(form: EndpointFormState): Record<string, unknown> {
  if (form.driver_type === "local") {
    return { root_path: form.local_root_path.trim() };
  }
  if (form.driver_type === "s3") {
    const cfg: Record<string, unknown> = {
      endpoint: form.s3_endpoint.trim(),
      region: form.s3_region.trim() || "auto",
      bucket: form.s3_bucket.trim(),
      access_key_id: form.s3_access_key_id.trim(),
      prefix: form.s3_prefix.trim(),
      public_cdn_url: form.s3_public_base_url.trim(),
      use_path_style: form.s3_force_path_style,
    };
    if (form.s3_secret_access_key.trim()) {
      cfg.secret_access_key = form.s3_secret_access_key.trim();
    }
    return cfg;
  }
  const cfg: Record<string, unknown> = {
    base_url: form.alist_base_url.trim(),
    root_path: form.alist_root_path.trim() || "/",
  };
  if (form.alist_token.trim()) cfg.token = form.alist_token.trim();
  if (form.alist_username.trim()) cfg.username = form.alist_username.trim();
  if (form.alist_password.trim()) cfg.password = form.alist_password.trim();
  return cfg;
}

interface PolicyFormState {
  id: string | null;
  name: string;
  description: string;
  sync_endpoint_ids: string[];
  async_endpoint_ids: string[];
  is_default: boolean;
}

const EMPTY_POLICY: PolicyFormState = {
  id: null,
  name: "",
  description: "",
  sync_endpoint_ids: [],
  async_endpoint_ids: [],
  is_default: false,
};

const ALL_ENDPOINTS = "__all__";

export default function StorageCenterPage() {
  const [endpoints, setEndpoints] = React.useState<StorageEndpoint[]>([]);
  const [policies, setPolicies] = React.useState<StoragePolicy[]>([]);
  const [jobs, setJobs] = React.useState<ScrubJob[]>([]);
  const [anomalies, setAnomalies] = React.useState<AssetReplica[]>([]);

  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  const [notice, setNotice] = React.useState<string | null>(null);

  const [testResults, setTestResults] = React.useState<Record<string, StorageTestResult>>({});
  const [testingId, setTestingId] = React.useState<string | null>(null);

  // Endpoint dialog
  const [epDialogOpen, setEpDialogOpen] = React.useState(false);
  const [epForm, setEpForm] = React.useState<EndpointFormState>(EMPTY_EP);
  const [savingEp, setSavingEp] = React.useState(false);
  const [scanTarget, setScanTarget] = React.useState<StorageEndpoint | null>(null);

  // Policy dialog
  const [polDialogOpen, setPolDialogOpen] = React.useState(false);
  const [polForm, setPolForm] = React.useState<PolicyFormState>(EMPTY_POLICY);
  const [savingPol, setSavingPol] = React.useState(false);
  const [deleteEpTarget, setDeleteEpTarget] = React.useState<StorageEndpoint | null>(null);
  const [deletePolTarget, setDeletePolTarget] = React.useState<StoragePolicy | null>(null);

  // Scrub controls
  const [scrubEndpointId, setScrubEndpointId] = React.useState<string>(ALL_ENDPOINTS);
  const [sampleRate, setSampleRate] = React.useState("1");
  const [triggering, setTriggering] = React.useState(false);

  const loadAll = React.useCallback(async () => {
    try {
      const [epList, polList, jobList, anomList] = await Promise.all([
        api.listStorageEndpoints(),
        api.listStoragePolicies(),
        api.listScrubJobs(),
        api.listReplicaAnomalies(),
      ]);
      setEndpoints(epList);
      setPolicies(polList);
      setJobs(jobList);
      setAnomalies(anomList);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) return;
      setError(err instanceof ApiError ? err.message : "存储状态加载失败。");
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const hasRunningJob = jobs.some((j) => j.status === "PENDING" || j.status === "RUNNING");

  React.useEffect(() => {
    if (!hasRunningJob) return;
    const timer = setInterval(() => {
      void loadAll();
    }, 3000);
    return () => clearInterval(timer);
  }, [hasRunningJob, loadAll]);

  const handleSaveEndpoint = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!epForm.name.trim()) {
      setError("请输入存储端点名称。");
      return;
    }
    setSavingEp(true);
    setError(null);
    const payload = {
      name: epForm.name.trim(),
      driver_type: epForm.driver_type,
      config: buildConfig(epForm),
      is_public_edge: epForm.is_public_edge,
      is_default_write: epForm.is_default_write,
      is_enabled: epForm.is_enabled,
      read_priority: Number.isFinite(Number(epForm.read_priority))
        ? Number(epForm.read_priority)
        : 100,
    };
    try {
      if (epForm.id) {
        await api.updateStorageEndpoint(epForm.id, payload);
        setNotice("存储端点已更新。");
      } else {
        await api.createStorageEndpoint(payload);
        setNotice("存储端点已创建。");
      }
      setEpDialogOpen(false);
      void loadAll();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "保存存储端点失败。");
    } finally {
      setSavingEp(false);
    }
  };

  const handleDeleteEndpoint = async (id: string) => {
    setError(null);
    try {
      await api.deleteStorageEndpoint(id);
      setDeleteEpTarget(null);
      setNotice("存储端点已删除。");
      void loadAll();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "删除存储端点失败。");
    }
  };

  const handleTestEndpoint = async (id: string) => {
    setTestingId(id);
    setError(null);
    try {
      const res = await api.testStorageEndpoint(id);
      setTestResults((prev) => ({ ...prev, [id]: res }));
      void loadAll();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "连通性测试失败。");
    } finally {
      setTestingId(null);
    }
  };

  const handleSavePolicy = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!polForm.name.trim() || polForm.sync_endpoint_ids.length === 0) {
      setError("请填写策略名称并至少选择一个同步写入端点。");
      return;
    }
    setSavingPol(true);
    setError(null);
    const payload = {
      name: polForm.name.trim(),
      description: polForm.description.trim(),
      sync_endpoint_ids: polForm.sync_endpoint_ids,
      async_endpoint_ids: polForm.async_endpoint_ids,
      is_default: polForm.is_default,
    };
    try {
      if (polForm.id) {
        await api.updateStoragePolicy(polForm.id, payload);
        setNotice("存储策略已更新。");
      } else {
        await api.createStoragePolicy(payload);
        setNotice("存储策略已创建。");
      }
      setPolDialogOpen(false);
      void loadAll();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "保存存储策略失败。");
    } finally {
      setSavingPol(false);
    }
  };

  const handleDeletePolicy = async (id: string) => {
    setError(null);
    try {
      await api.deleteStoragePolicy(id);
      setDeletePolTarget(null);
      setNotice("存储策略已删除。");
      void loadAll();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "删除存储策略失败。");
    }
  };

  const triggerScrub = async (jobType: "LIGHT_METADATA" | "DEEP_BLAKE3") => {
    setTriggering(true);
    setError(null);
    setNotice(null);
    const rateNum = Math.min(1, Math.max(0.01, Number(sampleRate) || 1));
    try {
      const job = await api.triggerScrubJob({
        job_type: jobType,
        endpoint_id: scrubEndpointId === ALL_ENDPOINTS ? null : scrubEndpointId,
        sample_rate: rateNum,
      });
      setNotice(`已启动巡检任务 ${job.job_type}。`);
      void loadAll();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "触发巡检失败。");
    } finally {
      setTriggering(false);
    }
  };

  const triggerHeal = async (replicaIds?: string[]) => {
    setTriggering(true);
    setError(null);
    setNotice(null);
    try {
      const job = await api.triggerHealJob({
        replica_ids: replicaIds,
        endpoint_id:
          !replicaIds && scrubEndpointId !== ALL_ENDPOINTS ? scrubEndpointId : null,
      });
      setNotice(`已启动修复任务 (${job.status})。`);
      void loadAll();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "触发修复失败。");
    } finally {
      setTriggering(false);
    }
  };

  const togglePolicyId = (field: "sync_endpoint_ids" | "async_endpoint_ids", id: string) => {
    const otherField = field === "sync_endpoint_ids" ? "async_endpoint_ids" : "sync_endpoint_ids";
    setPolForm((prev) => {
      const list = prev[field];
      const adding = !list.includes(id);
      const next = adding ? [...list, id] : list.filter((x) => x !== id);
      const nextOther = adding ? prev[otherField].filter((x) => x !== id) : prev[otherField];
      return { ...prev, [field]: next, [otherField]: nextOther };
    });
  };

  const endpointNameById = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const ep of endpoints) map.set(ep.id, ep.name);
    return map;
  }, [endpoints]);

  const healthyEndpoints = endpoints.filter((e) => e.status === "HEALTHY").length;
  const runningJobs = jobs.filter((j) => j.status === "RUNNING" || j.status === "PENDING").length;

  return (
    <StudioShell
      actions={
        <Button variant="ghost" size="sm" onClick={() => void loadAll()}>
          <RefreshCw className="size-4" />
          刷新
        </Button>
      }
    >
      <main className="mx-auto flex w-full max-w-[1440px] flex-1 flex-col gap-6 px-4 py-6 sm:px-6">
        <header className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <h1 className="text-xl font-semibold tracking-tight">多存储引擎与双层巡检</h1>
            <p className="mt-1 text-xs text-muted-foreground">
              管理本地磁盘、S3 对象存储与 AList 挂载端点，执行轻量元数据巡检与深度 BLAKE3 校验修复。
            </p>
          </div>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setPolForm(EMPTY_POLICY);
                setPolDialogOpen(true);
              }}
            >
              <Plus className="size-4" />
              新建策略
            </Button>
            <Button
              size="sm"
              onClick={() => {
                setEpForm(EMPTY_EP);
                setEpDialogOpen(true);
              }}
            >
              <Plus className="size-4" />
              添加端点
            </Button>
          </div>
        </header>

        {error && <Alert>{error}</Alert>}
        {notice && <Alert>{notice}</Alert>}

        <section className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <Card className="py-4">
            <CardHeader className="gap-1">
              <CardDescription>存储端点</CardDescription>
              <CardTitle className="text-2xl tabular-nums">{endpoints.length}</CardTitle>
            </CardHeader>
          </Card>
          <Card className="py-4">
            <CardHeader className="gap-1">
              <CardDescription>健康端点</CardDescription>
              <CardTitle className="text-2xl tabular-nums">{healthyEndpoints}</CardTitle>
            </CardHeader>
          </Card>
          <Card className="py-4">
            <CardHeader className="gap-1">
              <CardDescription>异常副本</CardDescription>
              <CardTitle className="text-2xl tabular-nums">{anomalies.length}</CardTitle>
            </CardHeader>
          </Card>
          <Card className="py-4">
            <CardHeader className="gap-1">
              <CardDescription>运行中任务</CardDescription>
              <CardTitle className="text-2xl tabular-nums">{runningJobs}</CardTitle>
            </CardHeader>
          </Card>
        </section>

        {/* Storage Endpoints */}
        <section className="flex flex-col gap-3">
          <h2 className="text-sm font-medium">存储端点</h2>
          {loading ? (
            <div className="text-xs text-muted-foreground">加载中</div>
          ) : endpoints.length === 0 ? (
            <Alert>尚未配置存储端点。</Alert>
          ) : (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
              {endpoints.map((ep) => {
                const test = testResults[ep.id];
                return (
                  <Card key={ep.id} className="gap-3 py-4">
                    <CardHeader className="gap-2">
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <CardTitle className="truncate text-sm">{ep.name}</CardTitle>
                          <CardDescription className="mt-1 text-xs uppercase">
                            {ep.driver_type} · 优先级 <span className="tabular-nums">{ep.read_priority}</span>
                          </CardDescription>
                        </div>
                        <Badge variant={endpointStatusBadgeVariant(ep.status)}>{ep.status}</Badge>
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {ep.is_public_edge && <Badge variant="outline">Public Edge</Badge>}
                        {ep.is_default_write && <Badge variant="outline">默认写入</Badge>}
                        {!ep.is_enabled && <Badge variant="outline">已停用</Badge>}
                      </div>
                    </CardHeader>
                    <CardContent className="flex flex-col gap-2 text-xs text-muted-foreground">
                      <div className="flex items-center justify-between tabular-nums">
                        <span>副本数 {ep.replica_count ?? 0}</span>
                        <span>异常 {ep.anomaly_count ?? 0}</span>
                      </div>
                      <div className="tabular-nums">
                        最近检测：{formatDateTime(ep.last_tested_at)}
                      </div>
                      {ep.last_error && (
                        <div className="break-all text-[11px] text-rose-500">{ep.last_error}</div>
                      )}
                      {test && (
                        <div className="rounded-md border bg-background px-2.5 py-1.5 text-[11px]">
                          <div className="flex items-center justify-between">
                            <span>{test.ok ? "连通正常" : "连通失败"}</span>
                            <span className="tabular-nums">{test.latency_ms} ms</span>
                          </div>
                          {test.message && <div className="mt-0.5 text-muted-foreground">{test.message}</div>}
                        </div>
                      )}
                      <div className="flex items-center gap-1.5 pt-1">
                        <Button
                          variant="outline"
                          size="sm"
                          className="h-7 flex-1 text-xs"
                          disabled={testingId === ep.id}
                          onClick={() => void handleTestEndpoint(ep.id)}
                        >
                          <Activity className="size-3.5" />
                          {testingId === ep.id ? "测试中" : "测试连通"}
                        </Button>
                        <Button
                          variant="outline"
                          size="sm"
                          className="h-7 text-xs"
                          onClick={() => setScanTarget(ep)}
                        >
                          <ScanSearch className="size-3.5" />
                          原位扫描
                        </Button>
                        <Button
                          variant="outline"
                          size="icon-sm"
                          className="size-7"
                          aria-label="编辑端点"
                          onClick={() => {
                            setEpForm(endpointToForm(ep));
                            setEpDialogOpen(true);
                          }}
                        >
                          <Pencil className="size-3.5" />
                        </Button>
                        <Button
                          variant="outline"
                          size="icon-sm"
                          className="size-7"
                          aria-label="删除端点"
                          onClick={() => setDeleteEpTarget(ep)}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </div>
                    </CardContent>
                  </Card>
                );
              })}
            </div>
          )}
        </section>

        <Separator />

        {/* Storage Policies */}
        <section className="flex flex-col gap-3">
          <h2 className="text-sm font-medium">存储策略</h2>
          {policies.length === 0 ? (
            <div className="text-xs text-muted-foreground">暂无存储策略。</div>
          ) : (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {policies.map((pol) => (
                <Card key={pol.id} className="gap-2 py-4">
                  <CardHeader>
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <CardTitle className="text-sm">{pol.name}</CardTitle>
                        {pol.is_default && <Badge variant="secondary">默认</Badge>}
                      </div>
                      <div className="flex items-center gap-1">
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="size-7"
                          aria-label="编辑策略"
                          onClick={() => {
                            setPolForm({
                              id: pol.id,
                              name: pol.name,
                              description: pol.description,
                              sync_endpoint_ids: [...pol.sync_endpoint_ids],
                              async_endpoint_ids: [...pol.async_endpoint_ids],
                              is_default: pol.is_default,
                            });
                            setPolDialogOpen(true);
                          }}
                        >
                          <Pencil className="size-3.5" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="size-7"
                          aria-label="删除策略"
                          onClick={() => setDeletePolTarget(pol)}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </div>
                    </div>
                    {pol.description && <CardDescription className="text-xs">{pol.description}</CardDescription>}
                  </CardHeader>
                  <CardContent className="flex flex-col gap-1.5 text-xs text-muted-foreground">
                    <div>
                      同步写入：
                      {pol.sync_endpoint_ids.map((id) => endpointNameById.get(id) ?? id).join("、") || "-"}
                    </div>
                    <div>
                      异步镜像：
                      {pol.async_endpoint_ids.map((id) => endpointNameById.get(id) ?? id).join("、") || "无"}
                    </div>
                  </CardContent>
                </Card>
              ))}
            </div>
          )}
        </section>

        <Separator />

        {/* Dual-Layer Scrub Controls */}
        <section className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="text-sm font-medium">双层巡检与自动修复</h2>
              <p className="text-xs text-muted-foreground">
                轻量元数据巡检核对存在性与文件大小；深度 BLAKE3 巡检抽样计算完整内容哈希。
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Select value={scrubEndpointId} onValueChange={setScrubEndpointId}>
                <SelectTrigger className="h-8 w-44 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={ALL_ENDPOINTS}>全部端点</SelectItem>
                  {endpoints.map((ep) => (
                    <SelectItem key={ep.id} value={ep.id}>
                      {ep.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <div className="flex items-center gap-1.5">
                <Label htmlFor="sample-rate" className="text-xs text-muted-foreground">采样率</Label>
                <Input
                  id="sample-rate"
                  type="number"
                  min={0.01}
                  max={1}
                  step={0.05}
                  value={sampleRate}
                  onChange={(e) => setSampleRate(e.target.value)}
                  className="h-8 w-20 text-xs tabular-nums"
                />
              </div>
              <Button
                variant="outline"
                size="sm"
                disabled={triggering}
                onClick={() => void triggerScrub("LIGHT_METADATA")}
              >
                轻量元数据巡检
              </Button>
              <Button
                size="sm"
                disabled={triggering}
                onClick={() => void triggerScrub("DEEP_BLAKE3")}
              >
                深度 BLAKE3 巡检
              </Button>
            </div>
          </div>

          <div className="rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>类型</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>采样率</TableHead>
                  <TableHead>进度</TableHead>
                  <TableHead>健康</TableHead>
                  <TableHead>异常</TableHead>
                  <TableHead>已修复</TableHead>
                  <TableHead>失败</TableHead>
                  <TableHead>摘要</TableHead>
                  <TableHead>创建时间</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {jobs.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={10} className="py-8 text-center text-xs text-muted-foreground">
                      暂无巡检任务记录。
                    </TableCell>
                  </TableRow>
                ) : (
                  jobs.map((job) => (
                    <TableRow key={job.id} className="text-xs">
                      <TableCell className="font-mono text-[11px]">{job.job_type}</TableCell>
                      <TableCell>
                        <Badge variant={scrubStatusBadgeVariant(job.status)}>{job.status}</Badge>
                      </TableCell>
                      <TableCell className="tabular-nums">{formatPercent(job.sample_rate)}</TableCell>
                      <TableCell className="tabular-nums">
                        {job.checked_replicas} / {job.total_replicas}
                      </TableCell>
                      <TableCell className="tabular-nums">{job.healthy_count}</TableCell>
                      <TableCell className="tabular-nums">{job.anomaly_count}</TableCell>
                      <TableCell className="tabular-nums">{job.healed_count}</TableCell>
                      <TableCell className="tabular-nums">{job.failed_count}</TableCell>
                      <TableCell className="max-w-xs truncate text-muted-foreground">
                        {job.error_message || job.summary || "-"}
                      </TableCell>
                      <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">
                        {formatDateTime(job.created_at)}
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        </section>

        <Separator />

        {/* Replica Anomalies */}
        <section className="flex flex-col gap-3 pb-6">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <ShieldAlert className="size-4 text-muted-foreground" />
              <h2 className="text-sm font-medium">副本异常队列</h2>
              <Badge variant={anomalies.length > 0 ? "anomaly" : "outline"} className="tabular-nums">
                {anomalies.length}
              </Badge>
            </div>
            <Button
              size="sm"
              disabled={triggering || anomalies.length === 0}
              onClick={() => void triggerHeal()}
            >
              <Wrench className="size-4" />
              一键从存活副本修复全部
            </Button>
          </div>

          <div className="rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>状态</TableHead>
                  <TableHead>端点</TableHead>
                  <TableHead>组件</TableHead>
                  <TableHead>相对路径</TableHead>
                  <TableHead>预期大小</TableHead>
                  <TableHead>实际大小</TableHead>
                  <TableHead>错误信息</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {anomalies.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={8} className="py-8 text-center text-xs text-muted-foreground">
                      当前未发现异常副本。
                    </TableCell>
                  </TableRow>
                ) : (
                  anomalies.map((rep) => (
                    <TableRow key={rep.id} className="text-xs">
                      <TableCell>
                        <Badge variant={replicaBadgeVariant(rep.status)}>{rep.status}</Badge>
                      </TableCell>
                      <TableCell>{rep.endpoint_name}</TableCell>
                      <TableCell className="font-mono text-[11px]">{rep.component_type}</TableCell>
                      <TableCell className="max-w-xs break-all font-mono text-[11px] text-muted-foreground">
                        {rep.storage_rel_path}
                      </TableCell>
                      <TableCell className="tabular-nums">{formatBytes(rep.expected_size)}</TableCell>
                      <TableCell className="tabular-nums">{formatBytes(rep.actual_size)}</TableCell>
                      <TableCell className="max-w-xs truncate text-rose-500">
                        {rep.error_message || "-"}
                      </TableCell>
                      <TableCell className="text-right">
                        <Button
                          variant="outline"
                          size="sm"
                          className="h-7 text-xs"
                          disabled={triggering}
                          onClick={() => void triggerHeal([rep.id])}
                        >
                          修复
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        </section>
      <StorageScanAgentsSection
        endpoints={endpoints}
        scanTarget={scanTarget}
        onClearScanTarget={() => setScanTarget(null)}
        onNotice={setNotice}
        onError={setError}
      />
      </main>

      {/* Endpoint Dialog */}
      <Dialog open={epDialogOpen} onOpenChange={setEpDialogOpen}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{epForm.id ? "编辑存储端点" : "添加存储端点"}</DialogTitle>
            <DialogDescription>支持本地目录 (local)、S3 兼容对象存储与 AList。</DialogDescription>
          </DialogHeader>
          <form onSubmit={handleSaveEndpoint} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ep-name" className="text-xs">端点名称</Label>
              <Input
                id="ep-name"
                value={epForm.name}
                onChange={(e) => setEpForm((p) => ({ ...p, name: e.target.value }))}
                placeholder="NAS 主盘"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label className="text-xs">驱动类型</Label>
              <Select
                value={epForm.driver_type}
                onValueChange={(v) => setEpForm((p) => ({ ...p, driver_type: v as EndpointType }))}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="local">local</SelectItem>
                  <SelectItem value="s3">s3</SelectItem>
                  <SelectItem value="alist">alist</SelectItem>
                </SelectContent>
              </Select>
            </div>

            {epForm.driver_type === "local" && (
              <div className="flex flex-col gap-1.5 sm:col-span-2">
                <Label htmlFor="ep-local-root" className="text-xs">根目录绝对路径</Label>
                <Input
                  id="ep-local-root"
                  value={epForm.local_root_path}
                  onChange={(e) => setEpForm((p) => ({ ...p, local_root_path: e.target.value }))}
                  placeholder="/data/photos"
                />
              </div>
            )}

            {epForm.driver_type === "s3" && (
              <>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="s3-ep" className="text-xs">Endpoint</Label>
                  <Input
                    id="s3-ep"
                    value={epForm.s3_endpoint}
                    onChange={(e) => setEpForm((p) => ({ ...p, s3_endpoint: e.target.value }))}
                    placeholder="https://xxx.r2.cloudflarestorage.com"
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="s3-region" className="text-xs">Region</Label>
                  <Input
                    id="s3-region"
                    value={epForm.s3_region}
                    onChange={(e) => setEpForm((p) => ({ ...p, s3_region: e.target.value }))}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="s3-bucket" className="text-xs">Bucket</Label>
                  <Input
                    id="s3-bucket"
                    value={epForm.s3_bucket}
                    onChange={(e) => setEpForm((p) => ({ ...p, s3_bucket: e.target.value }))}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="s3-prefix" className="text-xs">前缀（可选）</Label>
                  <Input
                    id="s3-prefix"
                    value={epForm.s3_prefix}
                    onChange={(e) => setEpForm((p) => ({ ...p, s3_prefix: e.target.value }))}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="s3-ak" className="text-xs">Access Key ID</Label>
                  <Input
                    id="s3-ak"
                    value={epForm.s3_access_key_id}
                    onChange={(e) => setEpForm((p) => ({ ...p, s3_access_key_id: e.target.value }))}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="s3-sk" className="text-xs">Secret Access Key</Label>
                  <Input
                    id="s3-sk"
                    type="password"
                    value={epForm.s3_secret_access_key}
                    onChange={(e) => setEpForm((p) => ({ ...p, s3_secret_access_key: e.target.value }))}
                    placeholder={epForm.id ? "留空保持不变" : ""}
                  />
                </div>
                <div className="flex flex-col gap-1.5 sm:col-span-2">
                  <Label htmlFor="s3-pub" className="text-xs">Public Base URL（Public Edge 用）</Label>
                  <Input
                    id="s3-pub"
                    value={epForm.s3_public_base_url}
                    onChange={(e) => setEpForm((p) => ({ ...p, s3_public_base_url: e.target.value }))}
                    placeholder="https://cdn.example.com"
                  />
                </div>
                <div className="flex items-center justify-between sm:col-span-2">
                  <Label htmlFor="s3-path-style" className="text-xs font-normal">Force Path Style</Label>
                  <Switch
                    id="s3-path-style"
                    checked={epForm.s3_force_path_style}
                    onCheckedChange={(v) => setEpForm((p) => ({ ...p, s3_force_path_style: v }))}
                  />
                </div>
              </>
            )}

            {epForm.driver_type === "alist" && (
              <>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="alist-url" className="text-xs">Base URL</Label>
                  <Input
                    id="alist-url"
                    value={epForm.alist_base_url}
                    onChange={(e) => setEpForm((p) => ({ ...p, alist_base_url: e.target.value }))}
                    placeholder="https://alist.example.com"
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="alist-root" className="text-xs">挂载根路径</Label>
                  <Input
                    id="alist-root"
                    value={epForm.alist_root_path}
                    onChange={(e) => setEpForm((p) => ({ ...p, alist_root_path: e.target.value }))}
                  />
                </div>
                <div className="flex flex-col gap-1.5 sm:col-span-2">
                  <Label htmlFor="alist-token" className="text-xs">API Token（可选）</Label>
                  <Input
                    id="alist-token"
                    type="password"
                    value={epForm.alist_token}
                    onChange={(e) => setEpForm((p) => ({ ...p, alist_token: e.target.value }))}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="alist-user" className="text-xs">用户名（可选）</Label>
                  <Input
                    id="alist-user"
                    value={epForm.alist_username}
                    onChange={(e) => setEpForm((p) => ({ ...p, alist_username: e.target.value }))}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="alist-pass" className="text-xs">密码（可选）</Label>
                  <Input
                    id="alist-pass"
                    type="password"
                    value={epForm.alist_password}
                    onChange={(e) => setEpForm((p) => ({ ...p, alist_password: e.target.value }))}
                  />
                </div>
              </>
            )}

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ep-priority" className="text-xs">读取优先级（数值越小越优先）</Label>
              <Input
                id="ep-priority"
                type="number"
                className="tabular-nums"
                value={epForm.read_priority}
                onChange={(e) => setEpForm((p) => ({ ...p, read_priority: Number(e.target.value) }))}
              />
            </div>

            <div className="flex flex-col justify-center gap-2">
              <div className="flex items-center justify-between">
                <Label htmlFor="ep-edge" className="text-xs font-normal">Public Edge</Label>
                <Switch
                  id="ep-edge"
                  checked={epForm.is_public_edge}
                  onCheckedChange={(v) => setEpForm((p) => ({ ...p, is_public_edge: v }))}
                />
              </div>
              <div className="flex items-center justify-between">
                <Label htmlFor="ep-default" className="text-xs font-normal">默认写入</Label>
                <Switch
                  id="ep-default"
                  checked={epForm.is_default_write}
                  onCheckedChange={(v) => setEpForm((p) => ({ ...p, is_default_write: v }))}
                />
              </div>
              <div className="flex items-center justify-between">
                <Label htmlFor="ep-enabled" className="text-xs font-normal">启用端点</Label>
                <Switch
                  id="ep-enabled"
                  checked={epForm.is_enabled}
                  onCheckedChange={(v) => setEpForm((p) => ({ ...p, is_enabled: v }))}
                />
              </div>
            </div>

            <DialogFooter className="pt-2 sm:col-span-2">
              <Button type="button" variant="outline" onClick={() => setEpDialogOpen(false)}>
                取消
              </Button>
              <Button type="submit" disabled={savingEp}>
                {savingEp ? "保存中" : "保存端点"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Policy Dialog */}
      <Dialog open={polDialogOpen} onOpenChange={setPolDialogOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{polForm.id ? "编辑存储策略" : "新建存储策略"}</DialogTitle>
            <DialogDescription>定义上传时的同步主写端点与异步镜像端点组合。</DialogDescription>
          </DialogHeader>
          <form onSubmit={handleSavePolicy} className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="pol-name" className="text-xs">策略名称</Label>
              <Input
                id="pol-name"
                value={polForm.name}
                onChange={(e) => setPolForm((p) => ({ ...p, name: e.target.value }))}
                placeholder="双活冷备"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="pol-desc" className="text-xs">说明</Label>
              <Input
                id="pol-desc"
                value={polForm.description}
                onChange={(e) => setPolForm((p) => ({ ...p, description: e.target.value }))}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label className="text-xs">同步写入端点</Label>
              <div className="flex flex-wrap gap-3">
                {endpoints.map((ep) => (
                  <label key={ep.id} className="flex items-center gap-2 text-xs">
                    <Checkbox
                      checked={polForm.sync_endpoint_ids.includes(ep.id)}
                      onCheckedChange={() => togglePolicyId("sync_endpoint_ids", ep.id)}
                    />
                    <span>{ep.name}</span>
                  </label>
                ))}
              </div>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label className="text-xs">异步镜像端点</Label>
              <div className="flex flex-wrap gap-3">
                {endpoints.map((ep) => (
                  <label key={ep.id} className="flex items-center gap-2 text-xs">
                    <Checkbox
                      checked={polForm.async_endpoint_ids.includes(ep.id)}
                      onCheckedChange={() => togglePolicyId("async_endpoint_ids", ep.id)}
                    />
                    <span>{ep.name}</span>
                  </label>
                ))}
              </div>
            </div>
            <div className="flex items-center justify-between">
              <Label htmlFor="pol-default" className="text-xs font-normal">设为默认策略</Label>
              <Switch
                id="pol-default"
                checked={polForm.is_default}
                onCheckedChange={(v) => setPolForm((p) => ({ ...p, is_default: v }))}
              />
            </div>
            <DialogFooter className="pt-2">
              <Button type="button" variant="outline" onClick={() => setPolDialogOpen(false)}>
                取消
              </Button>
              <Button type="submit" disabled={savingPol}>
                {savingPol ? "保存中" : "保存策略"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleteEpTarget}
        onOpenChange={(next) => !next && setDeleteEpTarget(null)}
        title="删除存储端点"
        description={`确认删除存储端点「${deleteEpTarget?.name ?? ""}」？请先确保该端点上的副本已迁移或不再使用。`}
        onConfirm={() => (deleteEpTarget ? handleDeleteEndpoint(deleteEpTarget.id) : undefined)}
      />

      <ConfirmDialog
        open={!!deletePolTarget}
        onOpenChange={(next) => !next && setDeletePolTarget(null)}
        title="删除存储策略"
        description={`确认删除存储策略「${deletePolTarget?.name ?? ""}」？`}
        onConfirm={() => (deletePolTarget ? handleDeletePolicy(deletePolTarget.id) : undefined)}
      />
    </StudioShell>
  );
}

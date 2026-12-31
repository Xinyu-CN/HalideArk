"use client";

import * as React from "react";
import dynamic from "next/dynamic";
import { useRouter } from "next/navigation";
import {
  ChevronLeft,
  ChevronRight,
  Folder,
  FolderPlus,
  Images,
  PanelLeft,
  PanelRight,
  Search,
  Share2,
  ShieldCheck,
  Tag as TagIcon,
  Trash2,
  Upload,
} from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CommandPalette, type CommandEntry } from "@/components/ui/command";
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
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import {
  Sidebar,
  SidebarContent,
  SidebarGroup,
  SidebarGroupLabel,
} from "@/components/ui/sidebar";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { PhotoWall } from "@/components/media/photo-wall";
import { AlbumsDialog } from "@/components/studio/albums-dialog";
import { AssetInspector } from "@/components/studio/asset-inspector";
import { FolderTree, flattenFolders } from "@/components/studio/folder-tree";
import { SharesDialog, type SharePreset } from "@/components/studio/shares-dialog";
import { StudioShell } from "@/components/studio/studio-shell";

const DarkroomLightbox = dynamic(
  () => import("@/components/media/darkroom-lightbox").then((m) => m.DarkroomLightbox),
  { ssr: false },
);

const UploadSheet = dynamic(
  () => import("@/components/studio/upload-sheet").then((m) => m.UploadSheet),
  { ssr: false },
);
import { api, ApiError, isAbortError } from "@/lib/api/client";
import type {
  Album,
  Asset,
  FolderNode,
  MediaType,
  ShareLink,
  StorageEndpoint,
  StoragePolicy,
  Tag,
} from "@/lib/api/types";
import { formatBytes, mediaTypeLabel } from "@/lib/format";
import { assetToLightboxItem, assetToWallItem } from "@/lib/media-items";
import { cn } from "@/lib/utils";

const PAGE_SIZE = 60;
const STORAGE_KEY_ORIGINAL = "lv_studio_original";

const MEDIA_FILTERS: { value: MediaType | "ALL"; label: string }[] = [
  { value: "ALL", label: "全部" },
  { value: "PHOTO", label: "照片" },
  { value: "LIVE_PHOTO", label: "实况" },
  { value: "VIDEO", label: "视频" },
];

const SOURCE_ALL = "__all__";

function useDebouncedValue<T>(value: T, delayMs: number): T {
  const [debounced, setDebounced] = React.useState(value);
  React.useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delayMs);
    return () => window.clearTimeout(timer);
  }, [value, delayMs]);
  return debounced;
}

export default function StudioWorkbenchPage() {
  const router = useRouter();

  const [folders, setFolders] = React.useState<FolderNode[]>([]);
  const [tags, setTags] = React.useState<Tag[]>([]);
  const [uploadSources, setUploadSources] = React.useState<string[]>([]);
  const [albums, setAlbums] = React.useState<Album[]>([]);
  const [shares, setShares] = React.useState<ShareLink[]>([]);
  const [endpoints, setEndpoints] = React.useState<StorageEndpoint[]>([]);
  const [policies, setPolicies] = React.useState<StoragePolicy[]>([]);

  const [assets, setAssets] = React.useState<Asset[]>([]);
  const [total, setTotal] = React.useState(0);
  const [page, setPage] = React.useState(1);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  const [notice, setNotice] = React.useState<string | null>(null);

  // Filters
  const [selectedFolderId, setSelectedFolderId] = React.useState<string | null>(null);
  const [mediaType, setMediaType] = React.useState<MediaType | "ALL">("ALL");
  const [uploadSource, setUploadSource] = React.useState<string>(SOURCE_ALL);
  const [selectedTags, setSelectedTags] = React.useState<string[]>([]);
  const [cameraModel, setCameraModel] = React.useState("");
  const [lensModel, setLensModel] = React.useState("");
  const [focalMin, setFocalMin] = React.useState("");
  const [focalMax, setFocalMax] = React.useState("");
  const [isoMin, setIsoMin] = React.useState("");
  const [isoMax, setIsoMax] = React.useState("");
  const [dateFrom, setDateFrom] = React.useState("");
  const [dateTo, setDateTo] = React.useState("");
  const [searchQuery, setSearchQuery] = React.useState("");

  // View and selection
  const [useOriginal, setUseOriginal] = React.useState(false);
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(new Set());
  const [activeAssetId, setActiveAssetId] = React.useState<string | null>(null);
  const [inspectedAsset, setInspectedAsset] = React.useState<Asset | null>(null);
  const [openIndex, setOpenIndex] = React.useState<number | null>(null);

  // Sheets & dialogs
  const [uploadOpen, setUploadOpen] = React.useState(false);
  const [albumsOpen, setAlbumsOpen] = React.useState(false);
  const [sharesOpen, setSharesOpen] = React.useState(false);
  const [sharePreset, setSharePreset] = React.useState<SharePreset | null>(null);
  const [mobileNavOpen, setMobileNavOpen] = React.useState(false);
  const [mobileInspectorOpen, setMobileInspectorOpen] = React.useState(false);
  const [confirmBatchDeleteOpen, setConfirmBatchDeleteOpen] = React.useState(false);
  const [batchDeleting, setBatchDeleting] = React.useState(false);

  const debouncedCamera = useDebouncedValue(cameraModel, 250);
  const debouncedLens = useDebouncedValue(lensModel, 250);
  const debouncedFocalMin = useDebouncedValue(focalMin, 250);
  const debouncedFocalMax = useDebouncedValue(focalMax, 250);
  const debouncedIsoMin = useDebouncedValue(isoMin, 250);
  const debouncedIsoMax = useDebouncedValue(isoMax, 250);
  const debouncedQuery = useDebouncedValue(searchQuery, 250);

  // Command search
  const [commandOpen, setCommandOpen] = React.useState(false);
  const [commandQuery, setCommandQuery] = React.useState("");
  const [commandAssets, setCommandAssets] = React.useState<Asset[]>([]);
  const [commandLoading, setCommandLoading] = React.useState(false);

  // Folder action dialogs
  const [createFolderOpen, setCreateFolderOpen] = React.useState(false);
  const [createFolderPrefix, setCreateFolderPrefix] = React.useState("");
  const [newFolderName, setNewFolderName] = React.useState("");

  const [renameTarget, setRenameTarget] = React.useState<FolderNode | null>(null);
  const [renameValue, setRenameValue] = React.useState("");

  const [deleteFolderTarget, setDeleteFolderTarget] = React.useState<FolderNode | null>(null);

  const [batchTagDialog, setBatchTagDialog] = React.useState<{
    mode: "folder" | "assets";
    folder?: FolderNode;
  } | null>(null);
  const [batchAddTags, setBatchAddTags] = React.useState("");
  const [batchRemoveTags, setBatchRemoveTags] = React.useState("");

  React.useEffect(() => {
    try {
      const saved = window.localStorage.getItem(STORAGE_KEY_ORIGINAL);
      if (saved === "1") setUseOriginal(true);
    } catch {
      // ignore storage access issues
    }
  }, []);

  const handleVariantChange = React.useCallback((original: boolean) => {
    setUseOriginal(original);
    try {
      window.localStorage.setItem(STORAGE_KEY_ORIGINAL, original ? "1" : "0");
    } catch {
      // ignore
    }
  }, []);

  React.useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setCommandOpen((open) => !open);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const loadMeta = React.useCallback(async () => {
    try {
      const [tree, tagList, sources, albumList, shareList, epList, polList] = await Promise.all([
        api.getFolderTree(),
        api.listTags(),
        api.listUploadSources(),
        api.listAlbums(),
        api.listShares(),
        api.listStorageEndpoints(),
        api.listStoragePolicies(),
      ]);
      setFolders(tree);
      setTags(tagList);
      setUploadSources(sources);
      setAlbums(albumList);
      setShares(shareList);
      setEndpoints(epList);
      setPolicies(polList);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) return;
      setError(err instanceof ApiError ? err.message : "工作台元信息加载失败。");
    }
  }, []);

  const loadAssets = React.useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.listAssets(
        {
          folder_id: selectedFolderId ?? undefined,
          include_subfolders: selectedFolderId ? true : undefined,
          media_type: mediaType === "ALL" ? undefined : mediaType,
          upload_source: uploadSource === SOURCE_ALL ? undefined : uploadSource,
          tags: selectedTags.length > 0 ? selectedTags.join(",") : undefined,
          camera_model: debouncedCamera.trim() || undefined,
          lens_model: debouncedLens.trim() || undefined,
          focal_min: debouncedFocalMin ? Number(debouncedFocalMin) : undefined,
          focal_max: debouncedFocalMax ? Number(debouncedFocalMax) : undefined,
          iso_min: debouncedIsoMin ? Number(debouncedIsoMin) : undefined,
          iso_max: debouncedIsoMax ? Number(debouncedIsoMax) : undefined,
          captured_from: dateFrom ? new Date(`${dateFrom}T00:00:00`).toISOString() : undefined,
          captured_to: dateTo ? new Date(`${dateTo}T23:59:59.999`).toISOString() : undefined,
          q: debouncedQuery.trim() || undefined,
          page,
          page_size: PAGE_SIZE,
        },
        signal,
      );
      setAssets(res.items);
      setTotal(res.total);
      setActiveAssetId((prev) => {
        if (prev && res.items.some((a) => a.id === prev)) return prev;
        return res.items[0]?.id ?? null;
      });
    } catch (err) {
      if (isAbortError(err)) return;
      if (err instanceof ApiError && err.status === 401) return;
      setError(err instanceof ApiError ? err.message : "资产列表加载失败。");
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [
    selectedFolderId,
    mediaType,
    uploadSource,
    selectedTags,
    debouncedCamera,
    debouncedLens,
    debouncedFocalMin,
    debouncedFocalMax,
    debouncedIsoMin,
    debouncedIsoMax,
    dateFrom,
    dateTo,
    debouncedQuery,
    page,
  ]);

  React.useEffect(() => {
    void loadMeta();
  }, [loadMeta]);

  React.useEffect(() => {
    const controller = new AbortController();
    void loadAssets(controller.signal);
    return () => controller.abort();
  }, [loadAssets]);

  const assetsRef = React.useRef<Asset[]>([]);
  assetsRef.current = assets;

  // Fetch full asset details (replicas + exif) for inspector.
  React.useEffect(() => {
    if (!activeAssetId) {
      setInspectedAsset(null);
      return;
    }
    const controller = new AbortController();
    api
      .getAsset(activeAssetId, controller.signal)
      .then((detail) => {
        if (!controller.signal.aborted) setInspectedAsset(detail);
      })
      .catch((err) => {
        if (isAbortError(err)) return;
        if (!controller.signal.aborted) {
          const fallback = assetsRef.current.find((a) => a.id === activeAssetId) ?? null;
          setInspectedAsset(fallback);
        }
      });
    return () => {
      controller.abort();
    };
  }, [activeAssetId]);

  // Command palette live search
  React.useEffect(() => {
    if (!commandOpen) return;
    const trimmed = commandQuery.trim();
    if (!trimmed) {
      setCommandAssets([]);
      return;
    }
    const controller = new AbortController();
    const timer = setTimeout(() => {
      setCommandLoading(true);
      api
        .listAssets({ q: trimmed, page_size: 12 }, controller.signal)
        .then((res) => {
          if (!controller.signal.aborted) setCommandAssets(res.items);
        })
        .catch((err) => {
          if (!isAbortError(err) && !controller.signal.aborted) setCommandAssets([]);
        })
        .finally(() => {
          if (!controller.signal.aborted) setCommandLoading(false);
        });
    }, 180);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [commandOpen, commandQuery]);

  const flatFolders = React.useMemo(() => flattenFolders(folders), [folders]);
  const activeFolder = React.useMemo(
    () => flatFolders.find((f) => f.id === selectedFolderId) ?? null,
    [flatFolders, selectedFolderId],
  );

  const wallItems = React.useMemo(() => assets.map(assetToWallItem), [assets]);
  const lightboxItems = React.useMemo(
    () => assets.map((asset) => assetToLightboxItem(asset, useOriginal)),
    [assets, useOriginal],
  );
  const selectedArray = React.useMemo(() => Array.from(selectedIds), [selectedIds]);
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  React.useEffect(() => {
    if (!loading && page > totalPages) {
      setPage(totalPages);
    }
  }, [loading, page, totalPages]);

  const lastSelectedIdRef = React.useRef<string | null>(null);

  const toggleSelect = React.useCallback((id: string, additive: boolean) => {
    setActiveAssetId(id);
    setSelectedIds((prev) => {
      const next = new Set(prev);
      const list = assetsRef.current;
      if (additive && lastSelectedIdRef.current) {
        const anchorIdx = list.findIndex((a) => a.id === lastSelectedIdRef.current);
        const targetIdx = list.findIndex((a) => a.id === id);
        if (anchorIdx >= 0 && targetIdx >= 0) {
          const [lo, hi] = anchorIdx < targetIdx ? [anchorIdx, targetIdx] : [targetIdx, anchorIdx];
          for (let i = lo; i <= hi; i += 1) {
            next.add(list[i].id);
          }
          lastSelectedIdRef.current = id;
          return next;
        }
      }
      if (next.has(id)) next.delete(id);
      else next.add(id);
      lastSelectedIdRef.current = id;
      return next;
    });
  }, []);

  const toggleTagFilter = (name: string) => {
    setSelectedTags((prev) =>
      prev.includes(name) ? prev.filter((t) => t !== name) : [...prev, name],
    );
    setPage(1);
  };

  const resetFilters = () => {
    setSelectedFolderId(null);
    setMediaType("ALL");
    setUploadSource(SOURCE_ALL);
    setSelectedTags([]);
    setCameraModel("");
    setLensModel("");
    setFocalMin("");
    setFocalMax("");
    setIsoMin("");
    setIsoMax("");
    setDateFrom("");
    setDateTo("");
    setSearchQuery("");
    setPage(1);
  };

  const hasFilters =
    selectedFolderId !== null ||
    mediaType !== "ALL" ||
    uploadSource !== SOURCE_ALL ||
    selectedTags.length > 0 ||
    !!cameraModel.trim() ||
    !!lensModel.trim() ||
    !!focalMin ||
    !!focalMax ||
    !!isoMin ||
    !!isoMax ||
    !!dateFrom ||
    !!dateTo ||
    !!searchQuery.trim();

  // Folder CRUD handlers
  const handleCreateFolderSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const raw = newFolderName.trim().replace(/^\/+|\/+$/g, "");
    if (!raw) return;
    const fullPath = createFolderPrefix ? `${createFolderPrefix}/${raw}` : raw;
    try {
      await api.createFolder(fullPath);
      setCreateFolderOpen(false);
      setNewFolderName("");
      setNotice(`已创建目录 ${fullPath}。`);
      void loadMeta();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "创建目录失败。");
    }
  };

  const handleRenameFolderSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!renameTarget || !renameValue.trim()) return;
    try {
      await api.renameFolder(renameTarget.id, renameValue.trim());
      setRenameTarget(null);
      setRenameValue("");
      setNotice("目录已重命名。");
      void loadMeta();
      void loadAssets();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "重命名目录失败。");
    }
  };

  const handleConfirmDeleteFolder = async () => {
    if (!deleteFolderTarget) return;
    try {
      await api.deleteFolder(deleteFolderTarget.id);
      if (selectedFolderId === deleteFolderTarget.id) setSelectedFolderId(null);
      setDeleteFolderTarget(null);
      setNotice("目录已删除。");
      void loadMeta();
      void loadAssets();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "删除目录失败。");
    }
  };

  const handleSyncFolderPhysical = async (node: FolderNode) => {
    setError(null);
    try {
      const res = await api.syncFolderPhysicalPath(node.id);
      setNotice(
        `目录 ${node.name} 已同步物理路径：成功 ${res.synced_replicas}，跳过 ${res.skipped_replicas}。`,
      );
      void loadAssets();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "同步物理路径失败。");
    }
  };

  const handleBatchTagSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!batchTagDialog) return;
    const add = batchAddTags
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    const remove = batchRemoveTags
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    if (add.length === 0 && remove.length === 0) return;
    try {
      if (batchTagDialog.mode === "folder" && batchTagDialog.folder) {
        const res = await api.batchTagFolder(batchTagDialog.folder.id, {
          add_tags: add,
          remove_tags: remove,
        });
        setNotice(`已更新 ${res.affected_assets} 项目录资源标签。`);
      } else {
        const res = await api.batchTagAssets({
          asset_ids: selectedArray,
          add_tags: add,
          remove_tags: remove,
        });
        setNotice(`已更新 ${res.affected_assets} 项选中资源标签。`);
      }
      setBatchTagDialog(null);
      setBatchAddTags("");
      setBatchRemoveTags("");
      void loadMeta();
      void loadAssets();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "批量标签操作失败。");
    }
  };

  const handleBatchVisibility = async (isPublic: boolean) => {
    if (selectedArray.length === 0) return;
    try {
      const res = await api.batchUpdateAssets({
        asset_ids: selectedArray,
        is_public: isPublic,
      });
      setNotice(`已更新 ${res.affected_assets} 项资源为${isPublic ? "公开" : "私密"}。`);
      void loadAssets();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "批量更新失败。");
    }
  };

  const handleBatchDelete = async () => {
    if (selectedArray.length === 0) return;
    setBatchDeleting(true);
    let deleted = 0;
    const targets = [...selectedArray];
    const concurrency = Math.min(4, targets.length);
    let cursor = 0;
    await Promise.all(
      Array.from({ length: concurrency }, async () => {
        while (cursor < targets.length) {
          const idx = cursor++;
          const id = targets[idx];
          try {
            await api.deleteAsset(id);
            deleted += 1;
          } catch {
            // continue deleting remaining selected items
          }
        }
      }),
    );
    setBatchDeleting(false);
    setConfirmBatchDeleteOpen(false);
    setSelectedIds(new Set());
    setNotice(`已删除 ${deleted} 项资产记录。`);
    void loadMeta();
    void loadAssets();
  };

  const commandEntries = React.useMemo<CommandEntry[]>(() => {
    const entries: CommandEntry[] = [
      {
        id: "act-upload",
        group: "操作",
        label: "上传文件或递归目录",
        icon: <Upload className="size-4 text-muted-foreground" />,
        onSelect: () => setUploadOpen(true),
      },
      {
        id: "act-albums",
        group: "操作",
        label: "管理相册",
        icon: <Images className="size-4 text-muted-foreground" />,
        onSelect: () => setAlbumsOpen(true),
      },
      {
        id: "act-shares",
        group: "操作",
        label: "管理分享与盲水印链接",
        icon: <Share2 className="size-4 text-muted-foreground" />,
        onSelect: () => {
          setSharePreset(null);
          setSharesOpen(true);
        },
      },
      {
        id: "act-storage",
        group: "导航",
        label: "存储与双层巡检",
        icon: <ShieldCheck className="size-4 text-muted-foreground" />,
        onSelect: () => router.push("/studio/storage"),
      },
      {
        id: "act-trace",
        group: "导航",
        label: "盲水印溯源控制台",
        icon: <Search className="size-4 text-muted-foreground" />,
        onSelect: () => router.push("/studio/watermark-trace"),
      },
    ];
    for (const f of flatFolders.slice(0, 12)) {
      entries.push({
        id: `dir-${f.id}`,
        group: "目录",
        label: f.display_path,
        hint: String(f.asset_count),
        icon: <Folder className="size-4 text-muted-foreground" />,
        onSelect: () => {
          setSelectedFolderId(f.id);
          setPage(1);
        },
      });
    }
    for (const asset of commandAssets) {
      entries.push({
        id: `asset-${asset.id}`,
        group: "资产搜索结果",
        label: asset.title || asset.original_filename,
        hint: `${mediaTypeLabel(asset.media_type)} ${formatBytes(asset.file_size)}`,
        onSelect: () => {
          setSearchQuery(commandQuery.trim());
          setActiveAssetId(asset.id);
          setPage(1);
        },
      });
    }
    return entries;
  }, [commandAssets, commandQuery, flatFolders, router]);

  const sidebarBody = (
    <SidebarContent>
      <SidebarGroup>
        <div className="flex items-center justify-between">
          <SidebarGroupLabel>目录树</SidebarGroupLabel>
          <Button
            variant="ghost"
            size="icon-sm"
            className="size-6"
            title="新建根目录"
            aria-label="新建根目录"
            onClick={() => {
              setCreateFolderPrefix("");
              setNewFolderName("");
              setCreateFolderOpen(true);
            }}
          >
            <FolderPlus className="size-3.5" />
          </Button>
        </div>
        <FolderTree
          nodes={folders}
          selectedFolderId={selectedFolderId}
          onSelect={(id) => {
            setSelectedFolderId(id);
            setPage(1);
            setMobileNavOpen(false);
          }}
          actions={{
            onCreateChild: (node) => {
              setCreateFolderPrefix(node.display_path.replace(/^\/+|\/+$/g, ""));
              setNewFolderName("");
              setCreateFolderOpen(true);
            },
            onBatchTag: (node) => {
              setBatchAddTags("");
              setBatchRemoveTags("");
              setBatchTagDialog({ mode: "folder", folder: node });
            },
            onShareFolder: (node) => {
              setSharePreset({
                sourceType: "FOLDER",
                folderId: node.id,
                title: node.name,
              });
              setSharesOpen(true);
            },
            onRename: (node) => {
              setRenameTarget(node);
              setRenameValue(node.name);
            },
            onDelete: (node) => setDeleteFolderTarget(node),
            onSyncPhysical: (node) => void handleSyncFolderPhysical(node),
          }}
        />
      </SidebarGroup>

      <Separator />

      <SidebarGroup className="gap-2">
        <SidebarGroupLabel>媒体类型</SidebarGroupLabel>
        <div className="grid grid-cols-2 gap-1">
          {MEDIA_FILTERS.map((filter) => (
            <Button
              key={filter.value}
              variant={mediaType === filter.value ? "secondary" : "ghost"}
              size="sm"
              className={cn(
                "h-7 justify-start px-2 text-xs",
                mediaType === filter.value && "bg-accent text-foreground",
              )}
              onClick={() => {
                setMediaType(filter.value);
                setPage(1);
              }}
            >
              {filter.label}
            </Button>
          ))}
        </div>
      </SidebarGroup>

      <Separator />

      <SidebarGroup className="gap-2.5">
        <SidebarGroupLabel>上传来源与 EXIF 筛选</SidebarGroupLabel>
        <Select
          value={uploadSource}
          onValueChange={(value) => {
            setUploadSource(value);
            setPage(1);
          }}
        >
          <SelectTrigger className="h-8 text-xs">
            <SelectValue placeholder="全部来源" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={SOURCE_ALL}>全部来源</SelectItem>
            {uploadSources.map((src) => (
              <SelectItem key={src} value={src}>
                {src}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <Input
          value={cameraModel}
          onChange={(e) => {
            setCameraModel(e.target.value);
            setPage(1);
          }}
          placeholder="相机型号"
          className="h-8 text-xs"
        />
        <Input
          value={lensModel}
          onChange={(e) => {
            setLensModel(e.target.value);
            setPage(1);
          }}
          placeholder="镜头型号"
          className="h-8 text-xs"
        />
        <div className="grid grid-cols-2 gap-1.5">
          <Input
            type="number"
            value={focalMin}
            onChange={(e) => {
              setFocalMin(e.target.value);
              setPage(1);
            }}
            placeholder="焦距 ≥"
            className="h-8 text-xs tabular-nums"
          />
          <Input
            type="number"
            value={focalMax}
            onChange={(e) => {
              setFocalMax(e.target.value);
              setPage(1);
            }}
            placeholder="焦距 ≤"
            className="h-8 text-xs tabular-nums"
          />
        </div>
        <div className="grid grid-cols-2 gap-1.5">
          <Input
            type="number"
            value={isoMin}
            onChange={(e) => {
              setIsoMin(e.target.value);
              setPage(1);
            }}
            placeholder="ISO ≥"
            className="h-8 text-xs tabular-nums"
          />
          <Input
            type="number"
            value={isoMax}
            onChange={(e) => {
              setIsoMax(e.target.value);
              setPage(1);
            }}
            placeholder="ISO ≤"
            className="h-8 text-xs tabular-nums"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Input
            type="date"
            value={dateFrom}
            onChange={(e) => {
              setDateFrom(e.target.value);
              setPage(1);
            }}
            aria-label="起始拍摄日期"
            className="h-8 text-xs tabular-nums"
          />
          <Input
            type="date"
            value={dateTo}
            onChange={(e) => {
              setDateTo(e.target.value);
              setPage(1);
            }}
            aria-label="结束拍摄日期"
            className="h-8 text-xs tabular-nums"
          />
        </div>
      </SidebarGroup>

      <Separator />

      <SidebarGroup className="gap-2">
        <SidebarGroupLabel>标签交集筛选</SidebarGroupLabel>
        <div className="flex flex-wrap gap-1.5">
          {tags.length === 0 ? (
            <span className="text-xs text-muted-foreground">暂无标签</span>
          ) : (
            tags.map((tag) => {
              const active = selectedTags.includes(tag.name);
              return (
                <button
                  key={tag.id}
                  type="button"
                  onClick={() => toggleTagFilter(tag.name)}
                  className={cn(
                    "inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] transition-colors",
                    active
                      ? "border-primary bg-primary text-primary-foreground"
                      : "border-border text-muted-foreground hover:bg-accent hover:text-foreground",
                  )}
                >
                  <span>{tag.name}</span>
                  <span className="tabular-nums opacity-75">{tag.asset_count}</span>
                </button>
              );
            })
          )}
        </div>
      </SidebarGroup>
    </SidebarContent>
  );

  return (
    <StudioShell
      fullHeight
      actions={
        <>
          <Button
            variant="ghost"
            size="icon-sm"
            className="size-8 md:hidden"
            aria-label="搜索资产与命令"
            onClick={() => setCommandOpen(true)}
          >
            <Search className="size-4" />
          </Button>
          <Button
            variant="outline"
            size="sm"
            className="hidden h-8 gap-2 px-2.5 text-xs text-muted-foreground md:inline-flex"
            onClick={() => setCommandOpen(true)}
          >
            <Search className="size-3.5" />
            <span>搜索</span>
            <kbd className="rounded-sm border bg-card px-1 text-[10px] font-mono">Cmd+K</kbd>
          </Button>
          <div className="mx-1 hidden h-8 items-center gap-2 rounded-md border bg-card px-2.5 lg:flex">
            <Label htmlFor="studio-variant-switch" className="text-[11px] font-normal text-muted-foreground">
              2K 快速预览
            </Label>
            <Switch
              id="studio-variant-switch"
              checked={useOriginal}
              onCheckedChange={handleVariantChange}
              aria-label="切换 2K 快速预览与无损原片"
            />
            <Label htmlFor="studio-variant-switch" className="text-[11px] font-normal text-foreground">
              无损原片
            </Label>
          </div>
          <Button variant="ghost" size="sm" onClick={() => setAlbumsOpen(true)}>
            <Images className="size-4" />
            <span className="hidden sm:inline">相册</span>
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              setSharePreset(null);
              setSharesOpen(true);
            }}
          >
            <Share2 className="size-4" />
            <span className="hidden sm:inline">分享</span>
          </Button>
          <Button size="sm" onClick={() => setUploadOpen(true)}>
            <Upload className="size-4" />
            <span>上传</span>
          </Button>
        </>
      }
    >
      <div className="flex min-h-0 flex-1 overflow-hidden">
        {/* Left Sidebar */}
        <Sidebar className="hidden w-64 lg:flex">{sidebarBody}</Sidebar>

        {/* Center Workspace */}
        <main className="flex min-w-0 flex-1 flex-col overflow-hidden">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b bg-background px-4 py-2.5">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <Button
                variant="outline"
                size="sm"
                className="h-7 px-2 text-xs lg:hidden"
                aria-label="打开目录与筛选抽屉"
                onClick={() => setMobileNavOpen(true)}
              >
                <PanelLeft className="size-3.5" />
                目录与筛选
              </Button>
              <span className="font-medium text-foreground">
                {activeFolder ? activeFolder.display_path : "全部资产"}
              </span>
              <Badge variant="outline" className="tabular-nums">
                {total} 项
              </Badge>
              {searchQuery && (
                <Badge variant="secondary" className="gap-1">
                  关键词: {searchQuery}
                </Badge>
              )}
              {selectedTags.map((t) => (
                <Badge key={t} variant="secondary">
                  #{t}
                </Badge>
              ))}
              {hasFilters && (
                <Button variant="ghost" size="sm" className="h-6 px-2 text-xs" onClick={resetFilters}>
                  清除筛选
                </Button>
              )}
            </div>
            <div className="flex items-center gap-2">
              {assets.length > 0 && (
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2 text-xs"
                  onClick={() => {
                    if (selectedIds.size === assets.length) {
                      setSelectedIds(new Set());
                    } else {
                      setSelectedIds(new Set(assets.map((a) => a.id)));
                    }
                  }}
                >
                  {selectedIds.size === assets.length ? "取消全选" : "全选当前页"}
                </Button>
              )}
              <Button
                variant="outline"
                size="sm"
                className="h-7 px-2 text-xs xl:hidden"
                aria-label="打开资产检查器"
                onClick={() => setMobileInspectorOpen(true)}
              >
                <PanelRight className="size-3.5" />
                属性
              </Button>
            </div>
          </div>

          {selectedIds.size > 0 && (
            <div className="flex flex-wrap items-center gap-2 border-b bg-card px-4 py-2 text-xs">
              <span className="tabular-nums font-medium">已选 {selectedIds.size} 项</span>
              <Separator orientation="vertical" className="h-4" />
              <Button
                variant="outline"
                size="sm"
                className="h-7 text-xs"
                onClick={() => {
                  setBatchAddTags("");
                  setBatchRemoveTags("");
                  setBatchTagDialog({ mode: "assets" });
                }}
              >
                <TagIcon className="size-3.5" />
                批量标签
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="h-7 text-xs"
                onClick={() => setAlbumsOpen(true)}
              >
                <Images className="size-3.5" />
                加入相册
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="h-7 text-xs"
                onClick={() => {
                  setSharePreset({
                    sourceType: "ASSETS",
                    assetIds: selectedArray,
                    title: `选集 (${selectedArray.length} 项)`,
                  });
                  setSharesOpen(true);
                }}
              >
                <Share2 className="size-3.5" />
                创建分享
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="h-7 text-xs"
                onClick={() => void handleBatchVisibility(true)}
              >
                设为公开
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="h-7 text-xs"
                onClick={() => void handleBatchVisibility(false)}
              >
                设为私密
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="h-7 text-xs"
                onClick={() => setConfirmBatchDeleteOpen(true)}
              >
                <Trash2 className="size-3.5" />
                删除
              </Button>
              <Button
                variant="ghost"
                size="sm"
                className="ml-auto h-7 text-xs"
                onClick={() => setSelectedIds(new Set())}
              >
                取消选择
              </Button>
            </div>
          )}

          <ScrollArea className="min-h-0 flex-1">
            <div className="flex flex-col gap-4 p-4">
              {error && <Alert>{error}</Alert>}
              {notice && (
                <Alert className="items-center justify-between">
                  <span>{notice}</span>
                  <Button variant="ghost" size="sm" className="h-6 px-2 text-xs" onClick={() => setNotice(null)}>
                    关闭
                  </Button>
                </Alert>
              )}

              {loading ? (
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
                  {Array.from({ length: 12 }).map((_, idx) => (
                    <Skeleton key={idx} className="aspect-[4/3] w-full rounded-md" />
                  ))}
                </div>
              ) : (
                <PhotoWall
                  items={wallItems}
                  onOpen={(index) => {
                    const target = assets[index];
                    if (target) setActiveAssetId(target.id);
                    setOpenIndex(index);
                  }}
                  targetRowHeight={210}
                  selectable
                  selectedIds={selectedIds}
                  onToggleSelect={toggleSelect}
                  showHealth
                  emptyText="当前筛选条件下没有资产。点击右上角上传以导入照片、实况或视频。"
                />
              )}

              {totalPages > 1 && (
                <div className="flex items-center justify-center gap-3 py-4">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={page <= 1 || loading}
                    onClick={() => setPage((p) => Math.max(1, p - 1))}
                  >
                    <ChevronLeft />
                    上一页
                  </Button>
                  <span className="text-xs tabular-nums text-muted-foreground">
                    {page} / {totalPages}
                  </span>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={page >= totalPages || loading}
                    onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
                  >
                    下一页
                    <ChevronRight />
                  </Button>
                </div>
              )}
            </div>
          </ScrollArea>
        </main>

        {/* Right Inspector */}
        <AssetInspector
          asset={inspectedAsset}
          useOriginal={useOriginal}
          onUpdated={(updated) => {
            setInspectedAsset(updated);
            setAssets((prev) => prev.map((a) => (a.id === updated.id ? { ...a, ...updated } : a)));
            void loadMeta();
          }}
          onDeleted={(assetId) => {
            setAssets((prev) => prev.filter((a) => a.id !== assetId));
            setSelectedIds((prev) => {
              const next = new Set(prev);
              next.delete(assetId);
              return next;
            });
            setActiveAssetId(null);
            setTotal((t) => Math.max(0, t - 1));
            void loadMeta();
          }}
          onOpenLightbox={() => {
            const idx = assets.findIndex((a) => a.id === activeAssetId);
            if (idx >= 0) setOpenIndex(idx);
          }}
        />
      </div>

      {/* Overlays */}
      <DarkroomLightbox
        items={lightboxItems}
        openIndex={openIndex}
        onClose={() => setOpenIndex(null)}
        variantToggle={{ original: useOriginal, onChange: handleVariantChange }}
      />

      <CommandPalette
        open={commandOpen}
        onOpenChange={setCommandOpen}
        entries={commandEntries}
        placeholder="搜索文件名、相机、目录或执行操作"
        value={commandQuery}
        onValueChange={setCommandQuery}
        loading={commandLoading}
        filter={!commandQuery.trim()}
      />

      <UploadSheet
        open={uploadOpen}
        onOpenChange={setUploadOpen}
        policies={policies}
        endpoints={endpoints}
        uploadSources={uploadSources}
        onUploaded={() => {
          void loadMeta();
          void loadAssets();
        }}
      />

      <AlbumsDialog
        open={albumsOpen}
        onOpenChange={setAlbumsOpen}
        albums={albums}
        selectedAssetIds={selectedArray}
        onChanged={() => void loadMeta()}
      />

      <SharesDialog
        open={sharesOpen}
        onOpenChange={setSharesOpen}
        shares={shares}
        folders={flatFolders}
        albums={albums}
        selectedAssetIds={selectedArray}
        preset={sharePreset}
        onChanged={() => void loadMeta()}
      />

      {/* Folder Create Dialog */}
      <Dialog open={createFolderOpen} onOpenChange={setCreateFolderOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{createFolderPrefix ? "新建子目录" : "新建根目录"}</DialogTitle>
            <DialogDescription>
              {createFolderPrefix
                ? `将在 ${createFolderPrefix} 下创建子目录。`
                : "支持多级路径，例如 2026/Tokyo。"}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleCreateFolderSubmit} className="flex flex-col gap-4">
            <Input
              autoFocus
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder={createFolderPrefix ? "Day1" : "2026/Tokyo"}
            />
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setCreateFolderOpen(false)}>
                取消
              </Button>
              <Button type="submit">创建</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Folder Rename Dialog */}
      <Dialog open={!!renameTarget} onOpenChange={(o) => !o && setRenameTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>重命名目录</DialogTitle>
            <DialogDescription>当前路径：{renameTarget?.display_path}</DialogDescription>
          </DialogHeader>
          <form onSubmit={handleRenameFolderSubmit} className="flex flex-col gap-4">
            <Input
              autoFocus
              value={renameValue}
              onChange={(e) => setRenameValue(e.target.value)}
            />
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setRenameTarget(null)}>
                取消
              </Button>
              <Button type="submit">保存</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Folder Delete Confirm */}
      <Dialog open={!!deleteFolderTarget} onOpenChange={(o) => !o && setDeleteFolderTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>删除目录</DialogTitle>
            <DialogDescription>
              确认删除逻辑目录 {deleteFolderTarget?.display_path}？请先确认该目录不再需要。
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteFolderTarget(null)}>
              取消
            </Button>
            <Button onClick={handleConfirmDeleteFolder}>确认删除</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Batch Tag Dialog */}
      <Dialog open={!!batchTagDialog} onOpenChange={(o) => !o && setBatchTagDialog(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              {batchTagDialog?.mode === "folder" ? "目录批量打标签" : "批量修改标签"}
            </DialogTitle>
            <DialogDescription>
              {batchTagDialog?.mode === "folder"
                ? `作用范围：${batchTagDialog.folder?.display_path}`
                : `作用范围：${selectedArray.length} 项选中资产`}
              ，多个标签用英文逗号分隔。
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleBatchTagSubmit} className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="batch-add-tags" className="text-xs">添加标签</Label>
              <Input
                id="batch-add-tags"
                value={batchAddTags}
                onChange={(e) => setBatchAddTags(e.target.value)}
                placeholder="例如 日本, 胶片感"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="batch-remove-tags" className="text-xs">移除标签</Label>
              <Input
                id="batch-remove-tags"
                value={batchRemoveTags}
                onChange={(e) => setBatchRemoveTags(e.target.value)}
                placeholder="可选"
              />
            </div>
            <DialogFooter className="pt-2">
              <Button type="button" variant="outline" onClick={() => setBatchTagDialog(null)}>
                取消
              </Button>
              <Button type="submit">执行</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={confirmBatchDeleteOpen}
        onOpenChange={setConfirmBatchDeleteOpen}
        title="批量删除资产"
        description={`确认删除当前选中的 ${selectedArray.length} 项资产记录？`}
        loading={batchDeleting}
        onConfirm={handleBatchDelete}
      />

      {/* Responsive Mobile/Tablet Folder & Filter Drawer */}
      <Sheet open={mobileNavOpen} onOpenChange={setMobileNavOpen}>
        <SheetContent side="left" className="flex h-full w-72 flex-col gap-0 p-0">
          <SheetHeader className="border-b px-4 py-3">
            <SheetTitle className="text-sm">目录与筛选</SheetTitle>
            <SheetDescription className="text-xs">
              按逻辑目录、媒体类型、上传来源或 EXIF 参数筛选。
            </SheetDescription>
          </SheetHeader>
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden bg-sidebar">
            {sidebarBody}
          </div>
        </SheetContent>
      </Sheet>

      {/* Responsive Mobile/Tablet Asset Inspector Drawer */}
      <Sheet open={mobileInspectorOpen} onOpenChange={setMobileInspectorOpen}>
        <SheetContent side="right" className="flex h-full w-80 flex-col gap-0 p-0 sm:max-w-sm">
          <SheetHeader className="border-b px-4 py-3">
            <SheetTitle className="text-sm">资产检查器</SheetTitle>
            <SheetDescription className="text-xs">
              查看 EXIF 技术参数、标签与多存储副本健康状态。
            </SheetDescription>
          </SheetHeader>
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
            <AssetInspector
              embedded
              asset={inspectedAsset}
              useOriginal={useOriginal}
              onUpdated={(updated) => {
                setInspectedAsset(updated);
                setAssets((prev) =>
                  prev.map((a) => (a.id === updated.id ? { ...a, ...updated } : a)),
                );
                void loadMeta();
              }}
              onDeleted={(assetId) => {
                setAssets((prev) => prev.filter((a) => a.id !== assetId));
                setSelectedIds((prev) => {
                  const next = new Set(prev);
                  next.delete(assetId);
                  return next;
                });
                setActiveAssetId(null);
                setTotal((t) => Math.max(0, t - 1));
                setMobileInspectorOpen(false);
                void loadMeta();
              }}
              onOpenLightbox={() => {
                const idx = assets.findIndex((a) => a.id === activeAssetId);
                if (idx >= 0) {
                  setMobileInspectorOpen(false);
                  setOpenIndex(idx);
                }
              }}
            />
          </div>
        </SheetContent>
      </Sheet>
    </StudioShell>
  );
}

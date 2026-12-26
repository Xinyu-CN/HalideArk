"use client";

import * as React from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { Aperture } from "lucide-react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ThemeToggle } from "@/components/media/theme-toggle";
import { api, ApiError } from "@/lib/api/client";

function LoginForm() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [username, setUsername] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  const rawNext = searchParams.get("next") ?? "/studio";
  const nextPath = rawNext.startsWith("/") && !rawNext.startsWith("//") ? rawNext : "/studio";

  React.useEffect(() => {
    let active = true;
    api
      .getCurrentUser()
      .then(() => {
        if (active) router.replace(nextPath);
      })
      .catch(() => {
        // not signed in
      });
    return () => {
      active = false;
    };
  }, [nextPath, router]);

  const handleSubmit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!username.trim() || !password) {
      setError("请输入管理员账号和密码。");
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      await api.login({ username: username.trim(), password });
      router.replace(nextPath);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "登录失败。");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Card className="w-full max-w-sm">
      <CardHeader>
        <div className="mb-2 flex items-center gap-2 text-foreground">
          <Aperture className="size-5" />
          <span className="text-sm font-semibold tracking-tight">LuminaVault</span>
        </div>
        <CardTitle>管理员登录</CardTitle>
        <CardDescription>输入凭据以进入个人摄影资产工作台。</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={handleSubmit} className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <Label htmlFor="login-username">用户名</Label>
            <Input
              id="login-username"
              autoFocus
              autoComplete="username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              placeholder="admin"
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="login-password">密码</Label>
            <Input
              id="login-password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder="输入密码"
            />
          </div>
          {error && <Alert>{error}</Alert>}
          <Button type="submit" disabled={submitting}>
            {submitting ? "登录中" : "登录"}
          </Button>
        </form>
      </CardContent>
    </Card>
  );
}

export default function LoginPage() {
  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center bg-background px-4">
      <div className="absolute right-4 top-4">
        <ThemeToggle />
      </div>
      <React.Suspense
        fallback={
          <Card className="w-full max-w-sm">
            <CardHeader>
              <CardTitle>管理员登录</CardTitle>
            </CardHeader>
          </Card>
        }
      >
        <LoginForm />
      </React.Suspense>
    </div>
  );
}

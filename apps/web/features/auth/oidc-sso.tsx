"use client";

import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "next/navigation";
import { z } from "zod";
import { parseWithFallback } from "@multica/core/api/schema";
import { Alert, AlertDescription } from "@multica/ui/components/ui/alert";
import { Button } from "@multica/ui/components/ui/button";
import { Shield } from "@multica/ui/icons";
import { useLocale } from "@multica/views/i18n";

const statusPath = "/auth/oidc/status";
const loginPath = "/auth/oidc/login";
const statusSchema = z.object({
  enabled: z.boolean(),
  provider_name: z.string().trim().min(1).default("SSO"),
  feishu_login_enabled: z.boolean().default(false),
});

const errors = new Map<string, [en: string, zh: string]>([
  ["not_configured", ["SSO is unavailable.", "单点登录当前不可用。"]],
  ["access_denied", ["SSO sign-in was canceled or denied.", "单点登录已取消或被拒绝。"]],
  ["account_disabled", ["This account is disabled.", "此账号已停用。"]],
  ["signup_prohibited", ["New account registration is disabled.", "当前不允许注册新账号。"]],
  ["email_not_allowed", ["This email is not allowed to sign in.", "此邮箱无法登录。"]],
  ["invalid_state", ["Your sign-in session expired or changed. Try again.", "登录会话已过期或变更，请重试。"]],
  ["invalid_code", ["The sign-in code is invalid or expired. Try again.", "登录授权码无效或已过期，请重试。"]],
  ["no_email", ["The SSO provider did not supply an email.", "单点登录服务未提供邮箱。"]],
  ["email_unverified", ["Verify your email with the SSO provider first.", "请先在单点登录服务中验证邮箱。"]],
  ["group_not_allowed", ["Your SSO groups do not have access.", "你所在的单点登录群组没有访问权限。"]],
  ["identity_mismatch", ["The SSO provider returned inconsistent account details.", "单点登录服务返回的账号信息不一致。"]],
  ["feishu_binding_conflict", ["This Feishu account conflicts with an existing account binding.", "这个飞书账号与已有绑定冲突。"]],
  ["feishu_binding_unavailable", ["Feishu account binding is unavailable. Contact your administrator.", "暂时无法绑定飞书账号，请联系管理员。"]],
  ["login_failed", ["SSO sign-in failed. Try again.", "单点登录失败，请重试。"]],
]);
const fallbackError = ["SSO sign-in failed. Try again.", "单点登录失败，请重试。"];

export function OidcSsoSection({ canStartFeishuLogin }: { canStartFeishuLogin: boolean }) {
  const isChinese = /^zh(?:-|$)/i.test(useLocale());
  const searchParams = useSearchParams();
  const errorCode = searchParams.get("sso_error");
  const isFeishuEntry = searchParams.get("entry") === "feishu";
  const query = searchParams.toString();
  const [status, setStatus] = useState<z.infer<typeof statusSchema> | null>(null);
  const enabled = status?.enabled === true;
  const feishuEnabled = enabled && status.feishu_login_enabled;
  const attemptedFeishuLogin = useRef(false);

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      try {
        const response = await fetch(statusPath, { signal: controller.signal });
        if (!response.ok) return;
        const raw: unknown = await response.json();
        if (controller.signal.aborted) return;
        const status = parseWithFallback<z.infer<typeof statusSchema> | null>(raw, statusSchema, null, {
          endpoint: "GET /auth/oidc/status",
        });
        setStatus(status);
      } catch {
        // Email sign-in is available when SSO status cannot be fetched.
      }
    })();
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (!feishuEnabled || !canStartFeishuLogin || !isFeishuEntry || errorCode || attemptedFeishuLogin.current) {
      return;
    }
    if (!/\bLark\/\d/.test(navigator.userAgent)) return;
    attemptedFeishuLogin.current = true;
    location.replace(`${loginPath}?${query}`);
  }, [canStartFeishuLogin, errorCode, feishuEnabled, isFeishuEntry, query]);

  if (!errorCode && !enabled) return null;

  const manualParams = new URLSearchParams(query);
  manualParams.delete("entry");
  const manualQuery = manualParams.toString();

  return (
    <div className="mb-2 flex flex-col gap-2">
      {errorCode && (
        <Alert variant="destructive">
          <AlertDescription>{(errors.get(errorCode) ?? fallbackError)[isChinese ? 1 : 0]}</AlertDescription>
        </Alert>
      )}
      {enabled && (
        <Button
          variant="outline"
          className="w-full"
          size="lg"
          nativeButton={false}
          role="link"
          render={<a href={manualQuery ? `${loginPath}?${manualQuery}` : loginPath} />}
        >
          <Shield />
          {isChinese ? "内部 SSO 登录" : "internal sso login"}
        </Button>
      )}
    </div>
  );
}

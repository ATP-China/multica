"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, errorCode, FeishuGroupChatIDSchema } from "@multica/core/api";
import { workspaceFeaturesOptions } from "@multica/core/billing";
import { issueKeys } from "@multica/core/issues/queries";
import type { Issue } from "@multica/core/types";
import { Button, buttonVariants } from "@multica/ui/components/ui/button";
import { toast } from "sonner";
import { useT } from "../../i18n";

export const issueFeishuGroupKey = "atp.feishu_group";

export function IssueFeishuGroupButton({ issue, wsId, guest }: { issue: Issue; wsId: string; guest: boolean }) {
  const { t } = useT("issues");
  const qc = useQueryClient();
  const features = useQuery(workspaceFeaturesOptions(wsId));
  const state = issue.metadata?.[issueFeishuGroupKey];
  const group = FeishuGroupChatIDSchema.safeParse(state);
  const queryKey = issueKeys.detail(wsId, issue.id);
  const create = useMutation({
    mutationFn: () => api.createIssueFeishuGroup(issue.id),
    onSuccess(result) {
      qc.setQueryData<Issue>(queryKey, (current) => current && ({
        ...current,
        metadata: { ...current.metadata, [issueFeishuGroupKey]: result.chat_id },
      }));
      if (result.skipped.length > 0) {
        toast.info(t(($) => $.feishu_group.skipped, { names: result.skipped.join(", ") }));
      }
    },
    onError(error) {
      switch (errorCode(error)) {
        case "feishu_no_bound_members":
          toast.error(t(($) => $.feishu_group.no_bound_members));
          break;
        case "feishu_group_unconfirmed":
          toast.error(t(($) => $.feishu_group.unconfirmed));
          break;
        case "feishu_too_many_members":
          toast.error(t(($) => $.feishu_group.invite_limit));
          break;
        default:
          toast.error(t(($) => $.feishu_group.failed));
      }
    },
    onSettled() { void qc.invalidateQueries({ queryKey }); },
  });

  if (group.success) {
    const href = `https://applink.feishu.cn/client/chat/open?${new URLSearchParams({ openChatId: group.data })}`;
    return <a href={href} target="_blank" rel="noopener noreferrer" className={buttonVariants({ size: "sm", variant: "secondary" })}>
      {t(($) => $.feishu_group.open)}
    </a>;
  }
  if (guest || features.data?.feishuIssueGroups !== true) return null;
  if (state !== undefined) {
    return <Button size="sm" variant="secondary" onClick={() => toast.info(t(($) => $.feishu_group.unconfirmed))}>
      {t(($) => $.feishu_group.check)}
    </Button>;
  }
  return <Button size="sm" variant="secondary" disabled={create.isPending} aria-busy={create.isPending} onClick={() => create.mutate()}>
    {create.isPending ? t(($) => $.feishu_group.creating) : t(($) => $.feishu_group.create)}
  </Button>;
}

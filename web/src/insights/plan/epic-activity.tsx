// An epic's activity, under its milestones: what happened to it, its
// milestones and its links, in the words of a task's timeline, and its
// comment threads, oldest first; earlier activity a page at a time; and the
// comment box at the end (@ to mention, the paperclip for files).

import { useMemo } from "react";
import { joinPhrases, t } from "@/lib/i18n";
import { useAttachmentsOn, useLookup } from "@/data/selectors";
import type { Epic } from "@/types/core";
import { CommentCard } from "@/detail/comment-card";
import { createComment } from "@/detail/comment-actions";
import { Line } from "@/detail/timeline";
import { commentHistory } from "@/detail/timeline-model";
import { Composer } from "@/docs/comments/composer";
import { buildActivity } from "@/insights/plan/epic-activity-model";
import { useEpicActivity, useEpicContents } from "@/insights/plan/epic-data";
import { Panel } from "@/insights/ui/panel";
import { Button } from "@/ui/button";
import { LoadFailed } from "@/ui/load-gate";
import { Loading } from "@/ui/spinner";

/** readOnly: shown, not commented on (the member may not change this project). */
export function EpicActivity({ epic, readOnly }: { epic: Epic; readOnly: boolean }) {
  const contents = useEpicContents(epic.id);
  const activity = useEpicActivity(epic.id);
  const comments = useLookup("messages");
  const files = useAttachmentsOn("message");
  const items = useMemo(
    () => buildActivity(epic.thread_id, activity.events, comments),
    [epic.thread_id, activity.events, comments],
  );
  const history = useMemo(() => commentHistory(activity.events), [activity.events]);
  const on = useMemo(() => ({ epic }), [epic]);
  const failed = activity.error || contents.error;
  const loading = !failed && (!contents.ready || activity.loading) && items.length === 0;

  return (
    <Panel title={t("epic.activity")} className="border-t border-line">
      <div className="max-w-3xl">
        {activity.more && (
          <Button
            variant="ghost"
            size="sm"
            className="mb-2"
            disabled={activity.loadingMore}
            onClick={activity.loadMore}
          >
            {t("epic.activity.earlier")}
          </Button>
        )}
        {loading ? (
          <Loading />
        ) : failed ? (
          // Either read missing would leave a feed that looks whole: the comments, or the changes, not in it.
          <LoadFailed
            error={failed}
            onRetry={() => {
              contents.retry();
              activity.retry();
            }}
          />
        ) : items.length === 0 ? (
          <p className="px-3 text-sm text-ink-3">{t("epic.activity.empty")}</p>
        ) : (
          <ol className="flex flex-col gap-2.5">
            {items.map((item) =>
              item.kind === "line" ? (
                <Line
                  key={item.id}
                  actorId={item.actorId}
                  at={item.at}
                  text={joinPhrases(item.phrases)}
                  quiet={item.quiet}
                />
              ) : (
                <li key={item.id}>
                  <CommentCard
                    on={on}
                    readOnly={readOnly}
                    comment={item.comment}
                    replies={item.replies}
                    files={files}
                    history={history}
                  />
                </li>
              ),
            )}
          </ol>
        )}
        {!readOnly && (
          <div className="mt-3">
            <Composer
              draft={`epic ${epic.id}`}
              projectId={epic.project_id}
              placeholder={t("epic.comment")}
              submitLabel={t("epic.commentSend")}
              onSubmit={({ body, files: given }) => createComment({ on, body, files: given })}
            />
          </div>
        )}
      </div>
    </Panel>
  );
}

import { useState, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";
import { botDisplayName, type Bot } from "@/lib/api";
import {
  automationApi,
  frequencies,
  week,
  type Schedule,
  type ScheduleInput,
} from "@/lib/automation";

const selectStyle = "h-9 w-full min-w-0 rounded-md border border-input bg-background px-2 text-sm";
const fieldStyle = "grid min-w-0 gap-1.5 text-sm font-medium";

export function ScheduleEditor({
  bot,
  initial,
  onClose,
  onSaved,
}: {
  bot: Bot;
  initial?: Schedule;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState<ScheduleInput>({
    name: initial?.name ?? "",
    content: initial?.content ?? "",
    to: initial?.to ?? "",
    frequency: initial?.frequency ?? "once",
    date: initial?.date ?? "",
    time: initial?.time ?? "09:00",
    weekday: initial?.frequency === "weekly" ? initial.weekday : 1,
    timezone: initial?.timezone ?? "Asia/Kuala_Lumpur",
    enabled: initial?.enabled ?? true,
  });
  const [custom, setCustom] = useState(!!initial?.to);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  function update(change: Partial<ScheduleInput>) {
    setDraft((d) => ({ ...d, ...change }));
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    if (custom && !draft.to.trim()) {
      setError("请填写收件人 ID");
      return;
    }
    setError("");
    setBusy(true);
    try {
      await automationApi.saveSchedule(
        bot.id,
        {
          ...draft,
          name: draft.name.trim(),
          timezone: draft.timezone.trim(),
          to: custom ? draft.to.trim() : "",
          date: draft.frequency === "once" ? draft.date : "",
          weekday: draft.frequency === "weekly" ? draft.weekday : 0,
        },
        initial?.id,
      );
      onSaved();
      onClose();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] grid-cols-1 overflow-y-auto rounded-xl sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{initial ? "编辑定时任务" : "新建定时任务"}</DialogTitle>
          <DialogDescription className="break-all">
            由 {botDisplayName(bot)} 发送微信文字通知。收件人需在发送前 24 小时内与机器人有过互动。
          </DialogDescription>
        </DialogHeader>
        <form className="min-w-0 space-y-4" onSubmit={save}>
          <label className={fieldStyle}>
            任务名称
            <Input
              required
              maxLength={80}
              placeholder="例如，周报提醒"
              value={draft.name}
              onChange={(e) => update({ name: e.target.value })}
            />
          </label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className={fieldStyle}>
              收件人
              <select
                className={selectStyle}
                value={custom ? "contact" : "owner"}
                onChange={(e) => setCustom(e.target.value === "contact")}
              >
                <option value="owner">当前扫码绑定的微信</option>
                <option value="contact">指定联系人</option>
              </select>
            </label>
            {custom && (
              <label className={fieldStyle}>
                收件人 ID
                <Input
                  required
                  maxLength={512}
                  placeholder="填写访客的 sender_id"
                  value={draft.to}
                  onChange={(e) => update({ to: e.target.value })}
                />
              </label>
            )}
          </div>
          <label className={fieldStyle}>
            通知内容
            <Textarea
              required
              maxLength={4000}
              rows={3}
              placeholder="输入要发送的文字"
              value={draft.content}
              onChange={(e) => update({ content: e.target.value })}
            />
          </label>
          <div className="grid grid-cols-2 gap-3">
            <label className={fieldStyle}>
              重复规则
              <select
                className={selectStyle}
                value={draft.frequency}
                onChange={(e) =>
                  update({ frequency: e.target.value as ScheduleInput["frequency"] })
                }
              >
                {Object.entries(frequencies).map(([k, v]) => (
                  <option key={k} value={k}>
                    {v}
                  </option>
                ))}
              </select>
            </label>
            {draft.frequency === "once" && (
              <label className={fieldStyle}>
                发送日期
                <Input
                  type="date"
                  required
                  value={draft.date}
                  onChange={(e) => update({ date: e.target.value })}
                />
              </label>
            )}
            {draft.frequency === "weekly" && (
              <label className={fieldStyle}>
                星期
                <select
                  className={selectStyle}
                  value={draft.weekday}
                  onChange={(e) => update({ weekday: Number(e.target.value) })}
                >
                  {week.map((day, i) => (
                    <option value={i} key={day}>
                      {day}
                    </option>
                  ))}
                </select>
              </label>
            )}
            <label className={fieldStyle}>
              发送时间
              <Input
                type="time"
                required
                value={draft.time}
                onChange={(e) => update({ time: e.target.value })}
              />
            </label>
            <label className={fieldStyle + " col-span-2 sm:col-span-1"}>
              时区（IANA）
              <Input
                list="schedule-zones"
                required
                maxLength={100}
                value={draft.timezone}
                onChange={(e) => update({ timezone: e.target.value })}
              />
            </label>
            <datalist id="schedule-zones">
              {[
                "Asia/Kuala_Lumpur",
                "Asia/Shanghai",
                "Asia/Singapore",
                "Asia/Hong_Kong",
                "Asia/Tokyo",
                "Europe/London",
                "America/New_York",
                "UTC",
              ].map((zone) => (
                <option key={zone} value={zone} />
              ))}
            </datalist>
          </div>
          <div className="flex items-center gap-2 text-sm">
            <Switch
              id="schedule-enabled"
              checked={draft.enabled}
              onCheckedChange={(enabled) => update({ enabled })}
            />
            <label htmlFor="schedule-enabled">保存后启用</label>
          </div>
          <p className="text-xs leading-5 text-muted-foreground">
            超过预定时间 15 分钟会跳过本次通知。
            {initial && "保存后会取消原任务尚未发送的排队通知。"}
          </p>
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter className="gap-2">
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              取消
            </Button>
            <Button disabled={busy} type="submit">
              {busy ? "保存中…" : "保存任务"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

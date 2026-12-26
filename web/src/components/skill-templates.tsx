import {
  ArrowRight,
  BookOpen,
  Clock3,
  IdCard,
  PackageSearch,
  Languages,
  Truck,
  type LucideIcon,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import type { Skill, SkillInput } from "@/lib/skills";

type Preset = {
  name: string;
  icon: LucideIcon;
  category: string;
  description: string;
  trigger: string;
  example: string;
} & ({ reply: string } | { operation: string; sample: string });

const presets: Preset[] = [
  {
    name: "使用指南",
    icon: BookOpen,
    category: "快捷回复",
    trigger: "使用指南",
    example: "使用指南",
    description: "告诉新访客如何找到可用功能。",
    reply: "欢迎使用！发送「菜单」查看可用功能。按菜单里的示例输入指令，即可开始使用。",
  },
  {
    name: "营业时间",
    icon: Clock3,
    category: "快捷回复",
    trigger: "营业时间",
    example: "营业时间",
    description: "填写服务时间和非工作时间的联系方式。",
    reply: "服务时间为周一至周五 09:00–18:00。其他时间请留言，我们会在下一个工作日回复。",
  },
  {
    name: "查询访客 ID",
    icon: IdCard,
    category: "快捷回复",
    trigger: "我的ID",
    example: "我的ID",
    description: "让访客查看自己在当前机器人下的标识。",
    reply: "你的访客 ID 是 {{sender_id}}。请仅在联系服务人员时提供此标识。",
  },
  {
    name: "订单查询",
    icon: PackageSearch,
    category: "业务查询",
    trigger: "查订单",
    example: "查订单 A1038",
    description: "按订单号向你的系统查询进度。",
    operation: "order_status",
    sample: "订单 A1038 已发货。",
  },
  {
    name: "物流跟踪",
    icon: Truck,
    category: "业务查询",
    trigger: "查物流",
    example: "查物流 SF123456",
    description: "向物流服务查询运单的最新状态。",
    operation: "shipment_status",
    sample: "快件已到达本地分拨中心。",
  },
  {
    name: "文本翻译",
    icon: Languages,
    category: "语言工具",
    trigger: "翻译",
    example: "翻译 Good morning",
    description: "将触发词后的文字交给你的翻译服务。",
    operation: "translate",
    sample: "早上好。",
  },
];

export function SkillTemplates({
  skills,
  onUse,
}: {
  skills: Skill[];
  onUse: (draft: Partial<SkillInput>) => void;
}) {
  return (
    <section className="space-y-5">
      <p className="text-sm text-muted-foreground">
        选择模板后可修改触发词和回复，保存后才会创建个人技能。接口模板需要你提供服务地址。
      </p>
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {presets.map((p) => {
          const isLocal = "reply" in p;
          const conflict = skills.some((s) => s.triggers.some((t) => t.pattern === p.trigger));
          return (
            <article
              key={p.name}
              className="flex min-w-0 flex-col gap-3 rounded-xl border bg-card p-5"
            >
              <div className="flex items-center gap-2">
                <p.icon className="size-5 text-primary" />
                <h3 className="font-semibold">{p.name}</h3>
                <span className="ml-auto text-[13px] text-muted-foreground">
                  {isLocal ? "静态回复" : "HTTP 接口"}
                </span>
              </div>
              <p className="text-sm text-muted-foreground">{p.description}</p>
              <div className="flex-1 space-y-2 rounded-lg bg-muted/50 p-3 text-sm leading-6">
                <p>
                  <span className="mr-2 text-muted-foreground">访客</span>
                  {p.example}
                </p>
                <p>
                  <span className="mr-2 text-muted-foreground">{isLocal ? "回复" : "示例"}</span>
                  {isLocal ? p.reply : p.sample}
                </p>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[13px] text-muted-foreground">
                  {conflict ? "触发词已使用，请修改" : isLocal ? "精确匹配" : "前缀匹配"}
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  aria-label={`使用模板 ${p.name}`}
                  onClick={() =>
                    onUse({
                      name: p.name,
                      category: p.category,
                      description: p.description,
                      usage_hint: p.example,
                      kind: isLocal ? "template" : "http",
                      triggers: [
                        { mode: isLocal ? "exact" : "prefix", pattern: conflict ? "" : p.trigger },
                      ],
                      template_body: isLocal ? p.reply : "",
                      extra_config: isLocal ? {} : { operation: p.operation },
                      daily_free_limit: 0,
                    })
                  }
                >
                  使用模板 <ArrowRight />
                </Button>
              </div>
            </article>
          );
        })}
      </div>
    </section>
  );
}

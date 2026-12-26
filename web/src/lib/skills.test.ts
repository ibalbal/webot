import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "./api";
import {
  customersApi,
  formatExtraConfig,
  formatTriggerLabel,
  isCustomerVipActive,
  normalizeSkill,
  normalizeTriggers,
  parseExtraConfigJson,
  routerApi,
  skillsApi,
} from "./skills";

afterEach(() => vi.unstubAllGlobals());

describe("skills helpers", () => {
  it("normalizes triggers from arrays and JSON strings", () => {
    expect(
      normalizeTriggers([
        { mode: "slash", pattern: "help" },
        { mode: "prefix", pattern: "查询" },
        { mode: "exact", pattern: "  " },
      ]),
    ).toEqual([
      { mode: "slash", pattern: "help" },
      { mode: "prefix", pattern: "查询" },
    ]);

    expect(normalizeTriggers('[{"mode":"regex","pattern":"^翻译\\\\s+"}]')).toEqual([
      { mode: "regex", pattern: "^翻译\\s+" },
    ]);
    expect(normalizeTriggers("not-json")).toEqual([]);
  });

  it("formats trigger badges cleanly for all modes", () => {
    expect(formatTriggerLabel({ mode: "slash", pattern: "menu" })).toBe("/menu");
    expect(formatTriggerLabel({ mode: "slash", pattern: "/menu" })).toBe("/menu");
    expect(formatTriggerLabel({ mode: "prefix", pattern: "搜索" })).toBe("搜索…");
    expect(formatTriggerLabel({ mode: "regex", pattern: "^天气" })).toBe("/^天气/");
    expect(formatTriggerLabel({ mode: "exact", pattern: "帮助" })).toBe("帮助");
  });

  it("validates and formats extra_config JSON objects", () => {
    expect(parseExtraConfigJson("")).toEqual({ value: {}, error: null });
    expect(parseExtraConfigJson('{"limit": 5}')).toEqual({ value: { limit: 5 }, error: null });
    expect(parseExtraConfigJson("[1,2]").error).toContain("JSON 对象");
    expect(parseExtraConfigJson("{bad").error).toContain("JSON 格式无效");
    expect(formatExtraConfig({})).toBe("");
    expect(formatExtraConfig({ a: 1 })).toContain('"a": 1');
  });

  it("detects active vs expired VIP customers", () => {
    expect(isCustomerVipActive({ plan: "free", vip_expires_at: 9999999999 }, 1000)).toBe(false);
    expect(isCustomerVipActive({ plan: "vip", vip_expires_at: 2000 }, 1000)).toBe(true);
    expect(isCustomerVipActive({ plan: "vip", vip_expires_at: 500 }, 1000)).toBe(false);
    expect(isCustomerVipActive({ plan: "vip", vip_expires_at: 0 }, 1000)).toBe(true);
  });

  it("keeps secret presence and permissions without caching old plaintext fields", () => {
    const skill = normalizeSkill({ secret: "private-value", has_secret: true, can_edit: false });
    expect(skill.has_secret).toBe(true);
    expect(skill.can_edit).toBe(false);
    expect(skill).not.toHaveProperty("secret");
  });

  it("normalizes raw skill payloads with safe defaults", () => {
    const skill = normalizeSkill({ id: "sk-1", name: "天气", kind: "http" });
    expect(skill.category).toBe("通用");
    expect(skill.access_level).toBe("all");
    expect(skill.timeout_sec).toBe(15);
    expect(skill.enabled).toBe(true);
    expect(skill.show_in_menu).toBe(true);
  });
});

describe("skills & customers API client", () => {
  it("calls v2 skills endpoints with proper encoding", async () => {
    const fetchMock = vi
      .fn()
      .mockImplementation(
        async () =>
          new Response(
            JSON.stringify({
              reply: "晴 24°C",
              consume: true,
              status: "ok",
              latency_ms: 42,
            }),
            { status: 200 },
          ),
      );
    vi.stubGlobal("fetch", fetchMock);

    const res = await skillsApi.test("sk/1", {
      query: "北京",
      is_vip: true,
      is_owner: false,
      points: 10,
    });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/skills/sk%2F1/test");
    expect(fetchMock.mock.calls[0][1].method).toBe("POST");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      query: "北京",
      is_vip: true,
      is_owner: false,
      points: 10,
    });
    expect(res.consume).toBe(true);
    expect(res.latency_ms).toBe(42);
  });

  it("calls menu-preview and bot-skill toggle endpoints", async () => {
    const fetchMock = vi
      .fn()
      .mockImplementation(
        async () => new Response(JSON.stringify({ menu: "=== 菜单 ===" }), { status: 200 }),
      );
    vi.stubGlobal("fetch", fetchMock);

    await skillsApi.menuPreview("bot-1", "vip");
    expect(fetchMock.mock.calls[0][0]).toBe("/api/bots/bot-1/menu-preview?role=vip");

    await skillsApi.setBotSkill("bot-1", "sk-1", false);
    expect(fetchMock.mock.calls[1][0]).toBe("/api/bots/bot-1/skills/sk-1");
    expect(fetchMock.mock.calls[1][1].method).toBe("PUT");
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ enabled: false });
  });

  it("calls customers, redemption codes, and usage log endpoints with query params", async () => {
    const fetchMock = vi
      .fn()
      .mockImplementation(
        async () =>
          new Response(JSON.stringify({ customers: [], total: 0, codes: [], logs: [] }), {
            status: 200,
          }),
      );
    vi.stubGlobal("fetch", fetchMock);

    await customersApi.list({ bot_id: "bot-1", plan: "vip", q: "wx", limit: 25, offset: 0 });
    expect(fetchMock.mock.calls[0][0]).toBe(
      "/api/customers?bot_id=bot-1&q=wx&plan=vip&limit=25&offset=0",
    );

    await customersApi.batchCreateCodes({
      count: 5,
      prefix: "VIP-",
      reward_type: "vip_days",
      reward_value: 30,
    });
    expect(fetchMock.mock.calls[1][0]).toBe("/api/redemption-codes/batch");
    expect(fetchMock.mock.calls[1][1].method).toBe("POST");

    await customersApi.listUsage({ bot_id: "bot-1", skill_id: "sk-1", limit: 50 });
    expect(fetchMock.mock.calls[2][0]).toBe(
      "/api/skill-usage?bot_id=bot-1&skill_id=sk-1&limit=50",
    );
  });

  it("calls routerApi simulate, samples CRUD, and builds export URLs", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            route_source: "ai_router",
            action: "call_skill",
            skill_slug: "weather",
            query: "上海",
            confidence: 0.94,
            model: "qwen-turbo",
            latency_ms: 145,
          }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            samples: [
              {
                id: 7,
                bot_id: "bot-1",
                customer_id: "c-1",
                sender_id: "u-1",
                route_source: "ai_router",
                user_input: "上海明天天气怎么样",
                context_json: "{}",
                available_skills_json: "[]",
                predicted_action: "call_skill",
                predicted_skill_slug: "weather",
                predicted_query: "上海",
                predicted_json: '{"action":"call_skill","skill_slug":"weather","query":"上海"}',
                confidence: 0.94,
                model_name: "qwen-turbo",
                latency_ms: 145,
                execution_status: "ok",
                label_status: "unreviewed",
                corrected_json: "",
                created_at: 1700000000,
              },
            ],
            total: 1,
            stats: { total: 1, verified: 0, corrected: 0, unreviewed: 1, rejected: 0 },
          }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ sample: { id: 7, label_status: "verified" } }), {
          status: 200,
        }),
      )
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true }), { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);

    const sim = await routerApi.simulate("bot/1", { content: "上海明天天气怎么样", role: "vip" });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/bots/bot%2F1/route-test");
    expect(fetchMock.mock.calls[0][1].method).toBe("POST");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      content: "上海明天天气怎么样",
      role: "vip",
    });
    expect(sim.skill_slug).toBe("weather");

    const listed = await routerApi.listSamples({
      bot_id: "bot-1",
      route_source: "ai_router",
      label_status: "unreviewed",
      limit: 20,
      offset: 0,
    });
    expect(fetchMock.mock.calls[1][0]).toBe(
      "/api/router-samples?bot_id=bot-1&route_source=ai_router&label_status=unreviewed&limit=20&offset=0",
    );
    expect(listed.samples).toHaveLength(1);
    expect(listed.stats.unreviewed).toBe(1);

    await routerApi.labelSample(7, { label_status: "verified" });
    expect(fetchMock.mock.calls[2][0]).toBe("/api/router-samples/7");
    expect(fetchMock.mock.calls[2][1].method).toBe("PUT");
    expect(JSON.parse(fetchMock.mock.calls[2][1].body)).toEqual({ label_status: "verified" });

    await routerApi.deleteSample(7);
    expect(fetchMock.mock.calls[3][0]).toBe("/api/router-samples/7");
    expect(fetchMock.mock.calls[3][1].method).toBe("DELETE");

    expect(
      routerApi.exportUrl({ bot_id: "bot-1", only_good: true, include_fast_path: true }),
    ).toBe("/api/router-samples/export?bot_id=bot-1&only_good=true&include_fast_path=true");
    expect(routerApi.exportUrl({ only_good: false, include_fast_path: false })).toBe(
      "/api/router-samples/export?only_good=false&include_fast_path=false",
    );
  });

  it("calls admin router config endpoints", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            enabled: true,
            configured: true,
            base_url: "http://127.0.0.1:11434/v1",
            api_key: "",
            has_api_key: false,
            model: "qwen2.5:7b",
            timeout_ms: 5000,
            system_prompt: "",
          }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true }), { status: 200 }))
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ ok: true, category: "success", message: "ok", elapsed_ms: 33 }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true }), { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);

    const cfg = await api.getRouterConfig();
    expect(fetchMock.mock.calls[0][0]).toBe("/api/admin/config/router");
    expect(cfg.model).toBe("qwen2.5:7b");

    await api.setRouterConfig({ enabled: true, model: "qwen-turbo", timeout_ms: 4000 });
    expect(fetchMock.mock.calls[1][0]).toBe("/api/admin/config/router");
    expect(fetchMock.mock.calls[1][1].method).toBe("PUT");

    const testRes = await api.testRouterConfig({
      base_url: "http://127.0.0.1:11434/v1",
      model: "qwen2.5:7b",
    });
    expect(fetchMock.mock.calls[2][0]).toBe("/api/admin/config/router/test");
    expect(fetchMock.mock.calls[2][1].method).toBe("POST");
    expect(testRes.elapsed_ms).toBe(33);

    await api.deleteRouterConfig();
    expect(fetchMock.mock.calls[3][0]).toBe("/api/admin/config/router");
    expect(fetchMock.mock.calls[3][1].method).toBe("DELETE");
  });
});

import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import {
  skillsApi,
  customersApi,
  routerApi,
  type SkillInput,
  type SkillPreviewRole,
  type SkillTestRequest,
  type CustomerUpdateInput,
  type BatchRedemptionCodesInput,
  type RouteTestRequest,
  type RouterSamplesListParams,
  type RouterSampleLabelInput,
} from "@/lib/skills";
import { queryKeys } from "@/lib/query-keys";

// ── Skills ──────────────────────────────────────────────

export function useSkills() {
  return useQuery({
    queryKey: queryKeys.skills.all(),
    queryFn: () => skillsApi.list(),
    staleTime: 15_000,
  });
}

export function useCreateSkill() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: SkillInput) => skillsApi.create(input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.skills.all() });
      qc.invalidateQueries({ queryKey: queryKeys.overviewStats() });
      qc.invalidateQueries({ queryKey: ["bots"] });
    },
  });
}

export function useUpdateSkill() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: Partial<SkillInput> }) =>
      skillsApi.update(id, input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.skills.all() });
      qc.invalidateQueries({ queryKey: queryKeys.overviewStats() });
      qc.invalidateQueries({ queryKey: ["bots"] });
    },
  });
}

export function useDeleteSkill() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => skillsApi.delete(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.skills.all() });
      qc.invalidateQueries({ queryKey: queryKeys.overviewStats() });
      qc.invalidateQueries({ queryKey: ["bots"] });
    },
  });
}

export function useTestSkill() {
  return useMutation({
    mutationFn: ({ id, payload }: { id: string; payload: SkillTestRequest }) =>
      skillsApi.test(id, payload),
  });
}

// ── Bot Skills & Menu Preview ───────────────────────────

export function useBotSkills(botId: string) {
  return useQuery({
    queryKey: queryKeys.bots.skills(botId),
    queryFn: () => skillsApi.listBotSkills(botId),
    enabled: !!botId,
    staleTime: 10_000,
  });
}

export function useSetBotSkill() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ botId, skillId, enabled }: { botId: string; skillId: string; enabled: boolean }) =>
      skillsApi.setBotSkill(botId, skillId, enabled),
    onSuccess: (_res, { botId }) => {
      qc.invalidateQueries({ queryKey: queryKeys.bots.skills(botId) });
      qc.invalidateQueries({ queryKey: ["bots", botId, "menu-preview"] });
    },
  });
}

export function useMenuPreview(botId: string, role: SkillPreviewRole) {
  return useQuery({
    queryKey: queryKeys.bots.menuPreview(botId, role),
    queryFn: () => skillsApi.menuPreview(botId, role),
    enabled: !!botId,
    staleTime: 5_000,
  });
}

// ── Customers, Redemption Codes, Usage Logs ─────────────

export function useCustomers(params: {
  bot_id?: string;
  q?: string;
  plan?: string;
  limit?: number;
  offset?: number;
}) {
  return useQuery({
    queryKey: queryKeys.customers.list(params),
    queryFn: () => customersApi.list(params),
    staleTime: 10_000,
  });
}

export function useUpdateCustomer() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, data }: { id: string; data: CustomerUpdateInput }) =>
      customersApi.update(id, data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["customers"] });
      qc.invalidateQueries({ queryKey: queryKeys.overviewStats() });
    },
  });
}

export function useRedemptionCodes(params: { bot_id?: string; limit?: number; offset?: number }) {
  return useQuery({
    queryKey: queryKeys.customers.codes(params),
    queryFn: () => customersApi.listCodes(params),
    staleTime: 10_000,
  });
}

export function useBatchCreateCodes() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: BatchRedemptionCodesInput) => customersApi.batchCreateCodes(input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["redemption-codes"] });
    },
  });
}

export function useDeleteRedemptionCode() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => customersApi.deleteCode(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["redemption-codes"] });
    },
  });
}

export function useSkillUsageLogs(params: {
  bot_id?: string;
  customer_id?: string;
  skill_id?: string;
  limit?: number;
}) {
  return useQuery({
    queryKey: queryKeys.customers.usage(params),
    queryFn: () => customersApi.listUsage(params),
    staleTime: 10_000,
  });
}

// ── AI Intent Router Simulator & Training Samples ───────

export function useRouteTest() {
  return useMutation({
    mutationFn: ({ botId, payload }: { botId: string; payload: RouteTestRequest }) =>
      routerApi.simulate(botId, payload),
  });
}

export function useRouterSamples(params: RouterSamplesListParams) {
  return useQuery({
    queryKey: queryKeys.routerSamples.list(params),
    queryFn: () => routerApi.listSamples(params),
    staleTime: 5_000,
  });
}

export function useLabelRouterSample() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, payload }: { id: number; payload: RouterSampleLabelInput }) =>
      routerApi.labelSample(id, payload),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.routerSamples.all() });
    },
  });
}

export function useDeleteRouterSample() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => routerApi.deleteSample(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.routerSamples.all() });
    },
  });
}

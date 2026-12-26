import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, type BotUpdateInput } from "@/lib/api";
import { queryKeys } from "@/lib/query-keys";

export function useBots() {
  return useQuery({
    queryKey: queryKeys.bots.all(),
    queryFn: async () => (await api.listBots()) || [],
    staleTime: 15_000,
  });
}

export function useBot(id: string) {
  return useQuery({
    queryKey: queryKeys.bots.all(),
    queryFn: async () => (await api.listBots()) || [],
    staleTime: 15_000,
    select: (bots) => bots.find((b) => b.id === id) ?? null,
  });
}

export function useOverviewStats() {
  return useQuery({
    queryKey: queryKeys.overviewStats(),
    queryFn: () => api.overviewStats(),
    staleTime: 15_000,
  });
}

export function useAvailableModels() {
  return useQuery({
    queryKey: queryKeys.config.availableModels(),
    queryFn: async () => {
      const models = await api.getAvailableModels();
      return Array.isArray(models) ? models : [];
    },
    staleTime: 5 * 60_000,
  });
}

export function useBotMessages(botId: string, limit = 30) {
  return useQuery({
    queryKey: queryKeys.bots.messages(botId, limit),
    queryFn: () => api.messages(botId, limit),
    enabled: !!botId,
    staleTime: 10_000,
  });
}

export function useDeleteBot() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteBot(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.bots.all() });
      qc.invalidateQueries({ queryKey: queryKeys.overviewStats() });
    },
  });
}

export function useUpdateBot() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, data }: { id: string; data: BotUpdateInput }) => api.updateBot(id, data),
    onSuccess: (_res, { id }) => {
      qc.invalidateQueries({ queryKey: queryKeys.bots.all() });
      qc.invalidateQueries({ queryKey: ["bots", id, "menu-preview"] });
    },
  });
}

export function useReconnectBot() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.reconnectBot(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.bots.all() }),
  });
}

export function useSetBotAI() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ botId, enabled }: { botId: string; enabled: boolean }) =>
      api.setBotAI(botId, enabled),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.bots.all() }),
  });
}

export function useSetBotAIModel() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ botId, model }: { botId: string; model: string }) =>
      api.setBotAIModel(botId, model),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.bots.all() }),
  });
}

export function useSetBotAIControl() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ botId, enabled }: { botId: string; enabled: boolean }) =>
      api.setBotAIControl(botId, enabled),
    onSuccess: (_res, { botId }) => {
      qc.invalidateQueries({ queryKey: queryKeys.bots.all() });
      qc.invalidateQueries({ queryKey: queryKeys.aiControl.overview(botId) });
    },
  });
}

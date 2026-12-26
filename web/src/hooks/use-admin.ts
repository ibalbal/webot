import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, type AIConfigInput, type RouterConfigInput } from "@/lib/api";
import { queryKeys } from "@/lib/query-keys";

// ── Queries ──────────────────────────────────────────────

export function useAdminUsers() {
  return useQuery({
    queryKey: queryKeys.admin.users(),
    queryFn: async () => (await api.listUsers()) || [],
    staleTime: 15_000,
  });
}

export function useAIConfig() {
  return useQuery({
    queryKey: queryKeys.admin.aiConfig(),
    queryFn: () => api.getAIConfig(),
    staleTime: 60_000,
  });
}

export function useRouterConfig() {
  return useQuery({
    queryKey: queryKeys.admin.routerConfig(),
    queryFn: () => api.getRouterConfig(),
    staleTime: 60_000,
  });
}

export function useRegistrationConfig() {
  return useQuery({
    queryKey: queryKeys.admin.registrationConfig(),
    queryFn: () => api.getRegistrationConfig(),
    staleTime: 60_000,
  });
}

// ── Mutations ────────────────────────────────────────────

export function useUpdateUserStatus() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, status }: { id: string; status: string }) =>
      api.updateUserStatus(id, status),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.admin.users() }),
  });
}

export function useDeleteUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deleteUser(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.admin.users() }),
  });
}

export function useSaveAIConfig() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: AIConfigInput) => api.setAIConfig(data),
    onSuccess: async () => {
      await Promise.all([
        qc.invalidateQueries({ queryKey: queryKeys.admin.aiConfig() }),
        qc.invalidateQueries({ queryKey: queryKeys.info() }),
        qc.invalidateQueries({ queryKey: queryKeys.config.availableModels() }),
      ]);
    },
  });
}

export function useTestAIConfig() {
  return useMutation({
    mutationFn: (data: AIConfigInput) => api.testAIConfig(data),
    retry: false,
  });
}

export function useSaveRouterConfig() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: RouterConfigInput) => api.setRouterConfig(data),
    onSuccess: async () => {
      await Promise.all([
        qc.invalidateQueries({ queryKey: queryKeys.admin.routerConfig() }),
        qc.invalidateQueries({ queryKey: queryKeys.info() }),
      ]);
    },
  });
}

export function useTestRouterConfig() {
  return useMutation({
    mutationFn: (data: RouterConfigInput) => api.testRouterConfig(data),
    retry: false,
  });
}

export function useDeleteRouterConfig() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.deleteRouterConfig(),
    onSuccess: async () => {
      await Promise.all([
        qc.invalidateQueries({ queryKey: queryKeys.admin.routerConfig() }),
        qc.invalidateQueries({ queryKey: queryKeys.info() }),
      ]);
    },
  });
}

export function useSetRegistrationConfig() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { enabled: string }) => api.setRegistrationConfig(data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.admin.registrationConfig() });
      qc.invalidateQueries({ queryKey: queryKeys.info() });
    },
  });
}

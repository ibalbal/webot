import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { queryKeys } from "@/lib/query-keys";

export function usePasskeys() {
  return useQuery({
    queryKey: queryKeys.passkeys(),
    queryFn: async () => (await api.listPasskeys()) || [],
  });
}

export function useDeletePasskey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.deletePasskey(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.passkeys() }),
  });
}

export function useRenamePasskey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, name }: { id: string; name: string }) => api.renamePasskey(id, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.passkeys() }),
  });
}

export function useChangePassword() {
  return useMutation({
    mutationFn: (data: { old_password: string; new_password: string }) =>
      api.changePassword(data),
  });
}

export function useUpdateUsername() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (username: string) => api.updateUsername(username),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.user() }),
  });
}

export function useUpdateProfile() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { display_name?: string; email?: string }) => api.updateProfile(data),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.user() }),
  });
}

export const queryKeys = {
  user: () => ["user"] as const,
  info: () => ["info"] as const,
  overviewStats: () => ["overview", "stats"] as const,

  bots: {
    all: () => ["bots"] as const,
    detail: (id: string) => ["bots", id] as const,
    skills: (id: string) => ["bots", id, "skills"] as const,
    menuPreview: (id: string, role: string) => ["bots", id, "menu-preview", role] as const,
    messages: (id: string, limit = 30, cursor?: string) =>
      ["bots", id, "messages", { limit, cursor }] as const,
  },

  skills: {
    all: () => ["skills"] as const,
  },

  routerSamples: {
    all: () => ["router-samples"] as const,
    list: (params: Record<string, any>) => ["router-samples", params] as const,
  },

  customers: {
    list: (params: Record<string, any>) => ["customers", params] as const,
    codes: (params: Record<string, any>) => ["redemption-codes", params] as const,
    usage: (params: Record<string, any>) => ["skill-usage", params] as const,
  },

  aiControl: {
    overview: (botId: string) => ["ai-control", botId] as const,
    task: (botId: string, taskId: string) => ["ai-control", botId, "task", taskId] as const,
  },

  admin: {
    users: () => ["admin", "users"] as const,
    aiConfig: () => ["admin", "ai-config"] as const,
    routerConfig: () => ["admin", "router-config"] as const,
    registrationConfig: () => ["admin", "registration-config"] as const,
  },

  config: {
    availableModels: () => ["config", "available-models"] as const,
  },

  passkeys: () => ["passkeys"] as const,
} as const;

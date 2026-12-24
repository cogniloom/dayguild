export interface SharedSource { baseId: string; kind: string; id: string; version: number; digest: string; fieldIds?: string[] }
export interface SharedOperation { op: string; input: unknown }
export interface SharedView { id: string; baseId: string; kind: string; version: number; parentId?: string; recordId?: string; ownerId?: string; archived?: boolean; createdAt?: string; updatedAt?: string; payload: Record<string, any>; content?: string }

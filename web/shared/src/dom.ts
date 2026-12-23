export const $ = <T = any>(id: string): T | null => document.getElementById(id) as T | null;

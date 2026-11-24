import { create } from "zustand";
import { setAuthExpiredHandler, toApiError, tokenStore } from "@/shared/services/http-client";
import { setPrefsOwner } from "@/shared/stores/ui-prefs.store";
import { authService } from "@/modules/auth/services/auth.service";
import type { AuthBranch, AuthCompany, AuthRole, AuthUser } from "@/modules/auth/types";

interface AuthState {
  ready: boolean;
  user: AuthUser | null;
  branch: AuthBranch | null;
  permissions: string[];
  company: AuthCompany | null;
  activeRole: AuthRole | null;
  availableRoles: AuthRole[];
  pendingBranches: AuthBranch[];
  /** "network" = sesi belum bisa dipulihkan karena server tak terjangkau (token tetap). */
  bootError: "network" | null;
  login: (identifier: string, password: string) => Promise<{ requiresBranchSelection: boolean }>;
  chooseBranch: (branchId: number) => Promise<void>;
  loadMe: () => Promise<void>;
  switchBranch: (branchId: number) => Promise<void>;
  /** Ganti role aktif lalu muat ulang izin (/auth/me). */
  switchRole: (roleId: number) => Promise<void>;
  logout: () => Promise<void>;
  /** Bersihkan sesi lokal saja (server sudah menolak sesi; tidak ada yang dicabut). */
  endSession: () => void;
  can: (perm: string) => boolean;
}

let expiredWired = false;

export const useAuthStore = create<AuthState>((set, get) => ({
  ready: false,
  user: null,
  branch: null,
  permissions: [],
  company: null,
  activeRole: null,
  availableRoles: [],
  pendingBranches: [],
  bootError: null,

  login: async (identifier, password) => {
    const res = await authService.login(identifier, password);
    tokenStore.set(res.accessToken, res.refreshToken);
    if (res.requiresBranchSelection || !res.branch) {
      // Tanpa cabang: tidak ada rute ber-permission yang bisa dituju, jadi
      // state parsial aman — LoginPage mengarah ke /select-branch.
      set({ user: res.user, branch: null, permissions: [], company: null, pendingBranches: res.branches ?? [], ready: true });
      return { requiresBranchSelection: true };
    }
    // JANGAN set user/branch dulu dengan permission kosong: Navigate
    // deklaratif di LoginPage bereaksi ke state parsial dan memantul ke /403
    // sebelum loadMe selesai. loadMe mengisi semuanya atomik.
    await get().loadMe();
    return { requiresBranchSelection: false };
  },

  chooseBranch: async (branchId) => {
    const { accessToken } = await authService.switchBranch(branchId);
    if (tokenStore.refresh) tokenStore.set(accessToken, tokenStore.refresh);
    await get().loadMe();
  },

  loadMe: async () => {
    try {
      const me = await authService.me();
      set({ user: me.user, branch: me.branch, permissions: me.permissions ?? [], company: me.company, activeRole: me.activeRole ?? null, availableRoles: me.availableRoles ?? [], pendingBranches: [], bootError: null, ready: true });
    } catch (err) {
      const status = toApiError(err).status;
      if (status === 401 || status === 403) {
        // Server menolak sesi: benar-benar habis.
        tokenStore.clear();
        set({ user: null, branch: null, permissions: [], company: null, activeRole: null, availableRoles: [], pendingBranches: [], bootError: null, ready: true });
      } else {
        // Jaringan putus/5xx: jangan buang token — tawarkan coba lagi.
        set({ bootError: "network", ready: true });
      }
    }
  },

  switchBranch: async (branchId) => {
    const { accessToken } = await authService.switchBranch(branchId);
    if (tokenStore.refresh) tokenStore.set(accessToken, tokenStore.refresh);
    await get().loadMe();
  },

  switchRole: async (roleId) => {
    const { accessToken } = await authService.switchRole(roleId);
    if (tokenStore.refresh) tokenStore.set(accessToken, tokenStore.refresh);
    await get().loadMe();
  },

  logout: async () => {
    // Tanpa access token tidak ada sesi server yang bisa dicabut.
    if (tokenStore.access) {
      try {
        await authService.logout();
      } catch {
        // Token mati pun sesi lokal tetap dibersihkan.
      }
    }
    get().endSession();
  },

  endSession: () => {
    tokenStore.clear();
    set({ user: null, branch: null, permissions: [], company: null, activeRole: null, availableRoles: [], pendingBranches: [], ready: true });
  },

  can: (perm) => get().permissions.includes(perm),
}));

// Preferensi tampilan (kolom, tampilan tersimpan, terakhir dibuka) mengikuti pengguna aktif.
useAuthStore.subscribe((s, prev) => {
  if (s.user?.id !== prev.user?.id) setPrefsOwner(s.user?.id);
});

/**
 * Sekali saat boot: refresh gagal total = tendang ke login.
 * Sesi sudah ditolak server, jadi cukup bersihkan sesi lokal: memanggil
 * POST /auth/logout di sini hanya menghasilkan 401 lagi (dulu memicu loop
 * logout tanpa henti, dan iterasi yang tersisa mencabut sesi login baru).
 */
export function wireAuthExpiry(onExpired: () => void) {
  if (expiredWired) return;
  expiredWired = true;
  setAuthExpiredHandler(() => {
    useAuthStore.getState().endSession();
    onExpired();
  });
}

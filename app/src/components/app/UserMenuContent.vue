<script setup lang="ts">
/**
 * The dropdown of a user menu: the links, the theme and "Sign out", which ends the session and goes to /login.
 * Attributes (side, align, class) reach the `DropdownMenuContent`.
 */
import { Check, LogOut, Moon, Sun } from "@lucide/vue";
import { RouterLink, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import {
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";
import { useSignOut } from "@/composables/useSignOut";
import { useThemeToggle } from "@/composables/useThemeToggle";
import type { LinkNavItem } from "@/lib/nav";

defineProps<{
  items: readonly LinkNavItem[];
  /** Id of the item of the page on screen, if any. */
  activeId?: string | null;
}>();

const router = useRouter();
const { isDark, toggle: toggleTheme } = useThemeToggle();
const endSession = useSignOut();

async function signOut(): Promise<void> {
  if (!(await endSession())) {
    toast.error("Could not sign out. Please try again.");
    return;
  }
  await router.push("/login");
}
</script>

<template>
  <DropdownMenuContent>
    <DropdownMenuItem
      v-for="item in items"
      :key="item.id"
      as-child
      :data-testid="`nav-${item.id}`"
    >
      <RouterLink
        v-if="item.href.startsWith('/')"
        :to="item.href"
        :aria-current="item.id === activeId ? 'page' : undefined"
        ><component :is="item.icon" />{{ item.label
        }}<Check v-if="item.id === activeId" class="ml-auto"
      /></RouterLink>
      <a v-else :href="item.href" target="_blank" rel="noopener noreferrer"
        ><component :is="item.icon" />{{ item.label
        }}<span class="sr-only">(opens in a new tab)</span></a
      >
    </DropdownMenuItem>
    <DropdownMenuItem data-testid="theme-menu-item" @select="toggleTheme">
      <Sun v-if="isDark" /><Moon v-else />{{
        isDark ? "Light theme" : "Dark theme"
      }}
    </DropdownMenuItem>
    <DropdownMenuSeparator />
    <DropdownMenuItem data-testid="sign-out" @select="signOut">
      <LogOut />Sign out
    </DropdownMenuItem>
  </DropdownMenuContent>
</template>

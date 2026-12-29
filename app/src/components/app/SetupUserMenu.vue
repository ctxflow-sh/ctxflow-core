<script setup lang="ts">
/** The user menu of the set-up screens, which have no sidebar: the account pages, docs, theme and sign out. */
import UserIdentity from "@/components/app/UserIdentity.vue";
import UserMenuContent from "@/components/app/UserMenuContent.vue";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ACCOUNT_NAV } from "@/lib/nav";
</script>

<template>
  <DropdownMenu>
    <DropdownMenuTrigger as-child>
      <Button
        variant="ghost"
        size="sm"
        class="max-w-full min-w-0"
        data-testid="setup-user-menu"
      >
        <UserIdentity />
      </Button>
    </DropdownMenuTrigger>
    <UserMenuContent
      side="bottom"
      align="end"
      class="min-w-56"
      :items="ACCOUNT_NAV"
    />
  </DropdownMenu>
</template>

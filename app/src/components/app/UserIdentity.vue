<script setup lang="ts">
/** What the button of a user menu shows: the initial and the email of the signed-in user. */
import { ChevronsUpDown } from "@lucide/vue";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { useSession } from "@/composables/useSession";

const session = useSession();
</script>

<template>
  <!-- `contents`: the three are laid out by the button itself. -->
  <span class="contents">
    <Avatar class="size-5 shrink-0">
      <AvatarFallback class="text-[10px] uppercase">{{
        session?.user.email.slice(0, 1)
      }}</AvatarFallback>
    </Avatar>
    <span class="min-w-0 flex-1 truncate text-xs" data-testid="user-email">{{
      session?.user.email
    }}</span>
    <ChevronsUpDown class="ml-auto size-4 shrink-0" />
  </span>
</template>

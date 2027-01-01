<script setup lang="ts">
/**
 * What the role may do with a rule: Silence or Unsilence, and the rest in a More menu. On the sheet of a rule Edit is
 * a button of its own.
 */
import { ChevronDown, Ellipsis } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import type { Silence } from "@/composables/useAlertActions";
import type { AlertsRuleBody as Rule } from "@/generated/api/types.gen";

defineProps<{
  rule: Rule;
  canSilence: boolean;
  canConfigure: boolean;
  busy: boolean;
  sheet?: boolean;
}>();
defineEmits<{
  silence: [value: Silence];
  edit: [];
  toggle: [];
  delete: [];
}>();

const SILENCES: ReadonlyArray<{
  value: Silence;
  id: string;
  label: string;
}> = [
  { value: "1h", id: "1h", label: "1 hour" },
  { value: "8h", id: "8h", label: "8 hours" },
  { value: "24h", id: "24h", label: "24 hours" },
  { value: "7d", id: "7d", label: "7 days" },
];
</script>

<template>
  <div class="flex items-center justify-end gap-1.5">
    <Button
      v-if="sheet && canConfigure"
      variant="outline"
      size="sm"
      :aria-label="`Edit ${rule.name}`"
      data-testid="alert-rule-edit"
      @click="$emit('edit')"
      >Edit</Button
    >
    <template v-if="canSilence">
      <Button
        v-if="rule.silenced"
        variant="outline"
        size="sm"
        :disabled="busy"
        data-testid="alert-rule-unsilence"
        @click="$emit('silence', 'off')"
        >Unsilence</Button
      >
      <DropdownMenu v-else-if="rule.enabled">
        <DropdownMenuTrigger as-child>
          <Button
            variant="outline"
            size="sm"
            :disabled="busy"
            data-testid="alert-rule-silence"
            >Silence<ChevronDown class="size-3.5"
          /></Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" class="min-w-48">
          <DropdownMenuLabel>Silence for</DropdownMenuLabel>
          <DropdownMenuItem
            v-for="s in SILENCES"
            :key="s.id"
            :data-testid="`alert-rule-silence-${s.id}`"
            @select="$emit('silence', s.value)"
            >{{ s.label }}</DropdownMenuItem
          >
          <DropdownMenuSeparator />
          <DropdownMenuItem
            data-testid="alert-rule-silence-indefinite"
            @select="$emit('silence', 'indefinite')"
            >Until I turn it back on</DropdownMenuItem
          >
        </DropdownMenuContent>
      </DropdownMenu>
    </template>
    <DropdownMenu v-if="canConfigure">
      <DropdownMenuTrigger as-child>
        <Button
          variant="outline"
          size="sm"
          class="w-8 px-0"
          :disabled="busy"
          :aria-label="`More actions for ${rule.name}`"
          data-testid="alert-rule-more"
          ><Ellipsis class="size-4"
        /></Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem
          v-if="!sheet"
          :aria-label="`Edit ${rule.name}`"
          data-testid="alert-rule-edit"
          @select="$emit('edit')"
          >Edit</DropdownMenuItem
        >
        <DropdownMenuItem
          data-testid="alert-rule-toggle"
          @select="$emit('toggle')"
          >{{ rule.enabled ? "Disable" : "Enable" }}</DropdownMenuItem
        >
        <DropdownMenuSeparator />
        <DropdownMenuItem
          variant="destructive"
          data-testid="alert-rule-delete"
          @select="$emit('delete')"
          >Delete</DropdownMenuItem
        >
      </DropdownMenuContent>
    </DropdownMenu>
  </div>
</template>

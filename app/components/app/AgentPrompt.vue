<script setup lang="ts">
/**
 * The prompt to paste into a coding agent, with a copy button. The text is fixed (no secret), so
 * what is copied is what is shown.
 */
import CodeBlock from "@/components/views/CodeBlock.vue";
import { agentPrompt } from "@/lib/agent-prompt";

const prompt = agentPrompt();
</script>

<template>
  <div class="flex min-w-0 flex-col gap-2">
    <p class="text-sm text-muted-foreground">
      Integrate with your coding agent: paste this prompt. It never contains the
      key; you set the key yourself.
    </p>
    <CodeBlock
      :code="prompt"
      testid="agent-prompt"
      label="Copy the coding-agent prompt"
    />
  </div>
</template>

<script setup lang="ts">
/** Visual reference of the ctxflow UI kit, built with the real components. */
import EdgePage from "@/components/app/EdgePage.vue";
import { useTitle } from "@vueuse/core";
import { nextTick, onMounted, ref, watch } from "vue";
import { toast } from "vue-sonner";
import { useColorMode } from "@/composables/useColorMode";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import KitLicense from "@/components/app/KitLicense.vue";
import KitVersion from "@/components/app/KitVersion.vue";
import KitAccountData from "@/components/app/KitAccountData.vue";
import KitDeletion from "@/components/app/KitDeletion.vue";
import KitSection from "@/components/app/KitSection.vue";
import KitWorkspace from "@/components/app/KitWorkspace.vue";
import LoginForm from "@/components/auth/LoginForm.vue";
import RegisterForm from "@/components/auth/RegisterForm.vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Kbd } from "@/components/ui/kbd";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";

useTitle("UI kit · ctxflow");

const SWATCHES = [
  ["Primary", "--primary"],
  ["Primary fg", "--primary-foreground"],
  ["Background", "--background"],
  ["Card", "--card"],
  ["Secondary", "--secondary"],
  ["Muted", "--muted"],
  ["Muted fg", "--muted-foreground"],
  ["Accent", "--accent"],
  ["Border", "--border"],
  ["Ring", "--ring"],
  ["Destructive", "--destructive"],
  ["Success", "--success"],
  ["Warning", "--warning"],
] as const;

const colorMode = useColorMode();
const swatchValues = ref<Record<string, string>>({});

/** Read the computed token values (they change with the theme). */
function readSwatches(): void {
  const style = getComputedStyle(document.documentElement);
  swatchValues.value = Object.fromEntries(
    SWATCHES.map(([, token]) => [token, style.getPropertyValue(token).trim()]),
  );
}

onMounted(readSwatches);
watch(
  () => colorMode.resolved.value,
  () => nextTick(readSwatches),
);

const provider = ref("anthropic");
const stream = ref(true);
const verbose = ref(false);
const progress = ref(64);
</script>

<template>
  <EdgePage data-testid="ui-kit">
    <div class="mx-auto w-full max-w-[980px] px-4 pt-4 pb-28 sm:px-6">
      <div class="flex items-center justify-between gap-4">
        <CtxflowLockup :size="26" />
      </div>
      <p class="mt-1.5 text-[15px] text-muted-foreground">
        UI kit &amp; component reference · shadcn-vue + Tailwind v4 · Aqua flow
        on obsidian
      </p>

      <KitSection title="Color tokens">
        <div class="grid grid-cols-[repeat(auto-fill,minmax(150px,1fr))] gap-3">
          <div
            v-for="[name, token] in SWATCHES"
            :key="token"
            class="overflow-hidden rounded-md border border-border"
            :data-testid="`swatch${token}`"
          >
            <div class="h-13.5" :style="{ background: `var(${token})` }" />
            <div class="bg-card px-2.5 py-2">
              <div class="text-xs font-medium">{{ name }}</div>
              <div
                class="font-mono text-[10.5px] text-muted-foreground uppercase"
              >
                {{ swatchValues[token] ?? token }}
              </div>
            </div>
          </div>
        </div>
      </KitSection>

      <KitSection title="Typography">
        <div
          v-for="row in [
            {
              meta: 'display / 600',
              cls: 'text-[44px] font-semibold tracking-[-0.03em]',
              text: 'Context, flowing.',
            },
            {
              meta: 'h2 / 600',
              cls: 'text-[30px] font-semibold tracking-[-0.02em]',
              text: 'Knowledge graph',
            },
            {
              meta: 'body / 400',
              cls: 'max-w-[52ch] text-base',
              text: 'Space Grotesk carries display and UI; the X is tinted to bridge into the mark.',
            },
            {
              meta: 'mono / 500',
              cls: 'font-mono text-[15px] text-brand-aqua',
              text: '$ ctx run --watch ./src',
            },
          ]"
          :key="row.meta"
          class="flex items-baseline gap-4.5 border-b border-border py-3.5"
        >
          <span
            class="w-30 flex-none font-mono text-[11px] text-muted-foreground"
            >{{ row.meta }}</span
          >
          <span :class="row.cls">{{ row.text }}</span>
        </div>
      </KitSection>

      <KitSection title="Buttons">
        <div class="flex flex-wrap items-center gap-3">
          <Button>Primary</Button>
          <Button variant="secondary">Secondary</Button>
          <Button variant="outline">Outline</Button>
          <Button variant="ghost">Ghost</Button>
          <Button variant="destructive">Destructive</Button>
          <Button variant="link">Link</Button>
        </div>
        <div class="mt-3.5 flex flex-wrap items-center gap-3">
          <Button size="sm">Small</Button>
          <Button>Default</Button>
          <Button size="lg">Large</Button>
          <Button
            ><CtxflowLogo variant="node" tone="mono" :size="16" /> With
            mark</Button
          >
          <Button disabled>Disabled</Button>
        </div>
      </KitSection>

      <KitSection title="Badges">
        <div class="flex flex-wrap items-center gap-3">
          <Badge>Primary</Badge>
          <Badge variant="secondary">Secondary</Badge>
          <Badge variant="soft">● Live</Badge>
          <Badge variant="outline">Outline</Badge>
          <Badge variant="soft">v1.0.0</Badge>
          <Badge variant="destructive">Failed</Badge>
        </div>
      </KitSection>

      <KitSection title="Form controls">
        <div class="grid grid-cols-1 items-start gap-3.5 sm:grid-cols-2">
          <div class="flex max-w-[340px] flex-col gap-1.75">
            <Label for="kit-workspace">Workspace</Label>
            <Input id="kit-workspace" placeholder="my-context" />
            <span class="text-xs text-muted-foreground"
              >Lowercase, no spaces.</span
            >
          </div>
          <div class="flex max-w-[340px] flex-col gap-1.75">
            <Label for="kit-provider">Provider</Label>
            <Select v-model="provider">
              <SelectTrigger id="kit-provider" class="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="openai">OpenAI</SelectItem>
                <SelectItem value="anthropic">Anthropic</SelectItem>
                <SelectItem value="local">Local</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div class="flex flex-col gap-1.75 sm:col-span-2">
            <Label for="kit-prompt">Prompt context</Label>
            <Textarea
              id="kit-prompt"
              :rows="3"
              placeholder="Describe the context window…"
            />
          </div>
          <div class="flex flex-wrap items-center gap-6 sm:col-span-2">
            <Label class="cursor-pointer gap-2.25 font-normal">
              <Switch v-model="stream" /> Stream tokens
            </Label>
            <Label class="cursor-pointer gap-2.25 font-normal">
              <Switch v-model="verbose" /> Verbose logs
            </Label>
            <Label class="cursor-pointer gap-2.25 font-normal">
              <Checkbox :default-value="true" /> Keep content in the edge
            </Label>
          </div>
        </div>
      </KitSection>

      <KitSection title="Surfaces">
        <Tabs default-value="graph">
          <TabsList>
            <TabsTrigger value="graph">Graph</TabsTrigger>
            <TabsTrigger value="flow">Flow</TabsTrigger>
            <TabsTrigger value="logs">Logs</TabsTrigger>
          </TabsList>
          <TabsContent value="graph" class="mt-4 space-y-2.5">
            <Alert status="success">
              <AlertTitle>Sync complete</AlertTitle>
              <AlertDescription>142 nodes indexed in 0.8s.</AlertDescription>
            </Alert>
            <Alert status="destructive">
              <AlertTitle>Rate limited</AlertTitle>
              <AlertDescription>Retrying in 5s…</AlertDescription>
            </Alert>
            <Alert status="warning">
              <AlertTitle>Stale index</AlertTitle>
              <AlertDescription
                >3 chunks point to a superseded version.</AlertDescription
              >
            </Alert>
          </TabsContent>
          <TabsContent value="flow" class="mt-4 space-y-3">
            <Progress v-model="progress" />
            <p class="text-sm text-muted-foreground">
              {{ progress }}% of sources observed.
            </p>
          </TabsContent>
          <TabsContent value="logs" class="mt-4 space-y-2">
            <Skeleton class="h-4 w-3/4" />
            <Skeleton class="h-4 w-1/2" />
            <Skeleton class="h-4 w-2/3" />
          </TabsContent>
        </Tabs>
      </KitSection>

      <KitSection title="Data">
        <div class="overflow-hidden rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Source</TableHead>
                <TableHead>Chunks</TableHead>
                <TableHead>Status</TableHead>
                <TableHead class="text-right">Last seen</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow>
                <TableCell class="font-mono text-[13px]"
                  >docs/policies.pdf</TableCell
                >
                <TableCell>412</TableCell>
                <TableCell><Badge variant="soft">● Current</Badge></TableCell>
                <TableCell class="text-right text-muted-foreground"
                  >2 min ago</TableCell
                >
              </TableRow>
              <TableRow>
                <TableCell class="font-mono text-[13px]"
                  >crm.accounts</TableCell
                >
                <TableCell>1 208</TableCell>
                <TableCell><Badge variant="outline">Stale</Badge></TableCell>
                <TableCell class="text-right text-muted-foreground"
                  >3 h ago</TableCell
                >
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </KitSection>

      <KitSection title="Overlays">
        <div class="flex flex-wrap items-center gap-3">
          <Dialog>
            <DialogTrigger as-child
              ><Button variant="outline">Open dialog</Button></DialogTrigger
            >
            <DialogContent>
              <DialogHeader>
                <DialogTitle>Rotate project key</DialogTitle>
                <DialogDescription
                  >The old key stops working in 24 hours. Agents must use the
                  new one.</DialogDescription
                >
              </DialogHeader>
              <DialogFooter>
                <Button variant="ghost">Cancel</Button>
                <Button>Rotate key</Button>
              </DialogFooter>
            </DialogContent>
          </Dialog>
          <DropdownMenu>
            <DropdownMenuTrigger as-child
              ><Button variant="outline">Open menu</Button></DropdownMenuTrigger
            >
            <DropdownMenuContent>
              <DropdownMenuLabel>Project</DropdownMenuLabel>
              <DropdownMenuSeparator />
              <DropdownMenuItem>Settings</DropdownMenuItem>
              <DropdownMenuItem>API keys</DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive">Delete</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
          <Tooltip>
            <TooltipTrigger as-child
              ><Button variant="ghost">Hover me</Button></TooltipTrigger
            >
            <TooltipContent>Evidence sealed at 10:42</TooltipContent>
          </Tooltip>
          <Button
            variant="secondary"
            @click="
              toast.success('Key created', {
                description: 'config_version 12',
              })
            "
          >
            Show toast
          </Button>
          <Avatar><AvatarFallback>OR</AvatarFallback></Avatar>
        </div>
      </KitSection>

      <KitSection title="Compact workspace">
        <KitWorkspace />
      </KitSection>

      <KitSection title="Code & terminal">
        <pre
          class="surface-terminal overflow-auto p-4.5 text-[13px] leading-relaxed"
        ><span class="text-muted-foreground"># install</span>
<span class="text-brand-aqua-bright">npx</span> ctxflow init
<span class="text-brand-aqua-bright">ctx</span> run <span class="text-[#9be7a0]">--watch</span> ./src</pre>
        <p class="mt-3 text-sm text-muted-foreground">
          Inline: run
          <code
            class="rounded-[6px] border border-border bg-muted px-1.5 py-px text-[13px]"
            >ctx --flow</code
          >
          then press <Kbd>⌘</Kbd> <Kbd>K</Kbd>.
        </p>
      </KitSection>

      <KitSection title="The mark · responsive">
        <div class="flex flex-wrap items-end gap-6.5">
          <div
            v-for="item in [
              { size: 72, cap: 'Graph · ≥48', animated: true },
              { size: 40, cap: '40', animated: false },
              { size: 24, cap: 'Node · 24', animated: false },
              { size: 16, cap: '16', animated: false },
            ]"
            :key="item.cap"
            class="flex flex-col items-center gap-2"
          >
            <CtxflowLogo :size="item.size" :animated="item.animated" />
            <span class="font-mono text-[10px] text-muted-foreground">{{
              item.cap
            }}</span>
          </div>
          <div class="flex flex-col items-center gap-2">
            <CtxflowLogo tone="mono" :size="40" class="text-foreground" />
            <span class="font-mono text-[10px] text-muted-foreground"
              >Mono</span
            >
          </div>
        </div>
      </KitSection>

      <KitSection title="License">
        <KitLicense />
      </KitSection>

      <KitSection title="Version">
        <KitVersion />
      </KitSection>

      <KitSection title="Success notice · bar">
        <div class="space-y-3 overflow-hidden rounded-md border border-border">
          <SuccessNotice title="Email confirmed" testid="kit-notice-bar" />
          <SuccessNotice
            title="Password updated"
            detail="Other sessions were signed out."
            testid="kit-notice-bar-detail"
          />
        </div>
      </KitSection>

      <KitSection title="Sign in · states">
        <div
          class="grid grid-cols-1 items-start justify-items-center gap-6 lg:grid-cols-2"
        >
          <LoginForm google-enabled github-enabled />
          <LoginForm error="cancelled" />
          <LoginForm sent />
          <LoginForm
            password-enabled
            prefill-email="you@example.com"
            :notice="{
              title: 'Email confirmed.',
              detail: 'Your account is ready.',
              testid: 'kit-notice-login',
            }"
          />
          <LoginForm google-enabled github-enabled pending />
        </div>
      </KitSection>

      <KitSection title="Sign up · states">
        <div
          class="grid grid-cols-1 items-start justify-items-center gap-6 lg:grid-cols-2"
        >
          <RegisterForm
            signup-open
            password-signup
            google-enabled
            github-enabled
            terms-url="https://example.com/terms"
          />
          <RegisterForm signup-open magic-link-enabled sent="link" />
          <RegisterForm signup-open password-signup sent="password" />
          <RegisterForm signup-open magic-link-enabled no-account />
          <RegisterForm />
        </div>
      </KitSection>

      <KitSection title="Account and data">
        <KitAccountData />
      </KitSection>

      <KitSection title="Deletion · grace period and delete now">
        <KitDeletion />
      </KitSection>
    </div>
  </EdgePage>
</template>

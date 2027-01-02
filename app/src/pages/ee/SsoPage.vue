<!-- SPDX-License-Identifier: LicenseRef-ctxflow-SUL -->
<script setup lang="ts">
/** Single sign-on of the active organization: its verified email domains and its OIDC connection (owner and admin). */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import { useRouter } from "vue-router";
import SsoConnection from "@/components/app/ee/SsoConnection.vue";
import SsoDomains from "@/components/app/ee/SsoDomains.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import FeatureGate from "@/components/app/FeatureGate.vue";
import PageNote from "@/components/app/PageNote.vue";
import QueryState from "@/components/app/QueryState.vue";
import SettingsSkeleton from "@/components/app/SettingsSkeleton.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { useClientNow } from "@/composables/useClientNow";
import { useCanManageLicense } from "@/composables/useLicenseStatus";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorCode } from "@/lib/errors";
import { getSsoSettingsOptions } from "@/generated/api/@tanstack/vue-query.gen";

useTitle("Single sign-on · ctxflow");

const router = useRouter();
const { can, role, failed } = useOrgRole();
const canManageLicense = useCanManageLicense();
const now = useClientNow();
const canConfigure = computed(() => can({ sso: ["configure"] }));

/** The shell has not read the role yet. */
const roleUnknown = computed(() => role.value === null && !failed.value);
/** The role is known and does not allow reading the settings: nothing is asked. */
const restricted = computed(
  () => role.value !== null && !can({ sso: ["read"] }),
);
const settings = useQuery(
  computed(() => ({
    ...getSsoSettingsOptions(),
    enabled: !roleUnknown.value && !restricted.value,
  })),
);
const unlicensed = computed(
  () => errorCode(settings.error.value) === "feature_not_licensed",
);
</script>

<template>
  <EdgePage data-testid="sso-page">
    <ViewHeader title="Single sign-on" />
    <SettingsSkeleton v-if="roleUnknown" />
    <PageNote v-else-if="restricted">
      Only an owner or admin can change single sign-on.
    </PageNote>
    <template v-else>
      <PageNote>
        Members with an email at a verified domain sign in through your identity
        provider. Sign-in with SSO starts once a domain is verified and the
        connection is on.
      </PageNote>
      <div v-if="unlicensed" class="px-4 py-6">
        <FeatureGate
          :error="settings.error.value"
          :feature-labels="{ sso: 'Single sign-on' }"
          :can-manage="canManageLicense"
          @open="router.push('/license')"
        />
      </div>
      <QueryState
        v-else
        page
        :pending="settings.isPending.value || now === null"
        :error="settings.error.value"
        @retry="settings.refetch()"
      >
        <template v-if="settings.data.value && now !== null">
          <SsoDomains
            :domains="settings.data.value.domains"
            :now="now"
            :can-configure="canConfigure"
          />
          <SsoConnection
            :connection="settings.data.value.connection"
            :redirect-uri="settings.data.value.redirectUri"
            :can-configure="canConfigure"
          />
        </template>
      </QueryState>
    </template>
  </EdgePage>
</template>

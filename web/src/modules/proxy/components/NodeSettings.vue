<template>
  <PageSettings title="证书与预设" :panels="panels" />
</template>

<script setup lang="ts">
import PageSettings from '../../../components/PageSettings.vue';
import CertificatesPanel from '../../system/components/CertificatesPanel.vue';
import RealityPresetsPanel from '../../system/components/RealityPresetsPanel.vue';

const panels = [CertificatesPanel, RealityPresetsPanel];
</script>

<script setup lang="ts">
const paths = {
  logo: "M2 7 12 2l10 5-10 5zM2 12l10 5 10-5M2 17l10 5 10-5",
  server: "M3 4h18v6H3zM3 14h18v6H3zM7 7h1m-1 10h1",
  play: "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M10 8l6 4-6 4z",
  queue: "M4 6h2m4 0h10M4 12h2m4 0h10M4 18h2m4 0h10",
  alert: "M12 3 1 21h22zM12 10v4m0 3v.1",
  refresh: "M20 10a8 8 0 1 0 0 5M20 4v6h-6",
  pulse: "M2 12h5l3-9 4 18 3-9h5",
};
defineProps<{ name: keyof typeof paths }>();
</script>

<template>
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"
    stroke-linejoin="round" stroke-linecap="round" aria-hidden="true">
    <path :d="paths[name]"/>
  </svg>
</template>

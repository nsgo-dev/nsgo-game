# Clearcoat material resource fields

The material resource now carries clearcoat strength and roughness as validated scalar fields. This establishes the stable YAML and scene hot-reload contract before renderer uniform and shader integration, which remains a follow-up to avoid changing the shared PBR layout in the same patch.

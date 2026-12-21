package rhythm

// SchemaURL is where the JSON Schema of version 1 beat maps is published. EncodeBeatMap names it in a yaml-language-server comment on the file's first line, so editors and AI tools validate and complete beat maps as they are written.
const SchemaURL = "https://nsgo.games/schemas/beatmap.v1.json"

// SchemaComment is the first line EncodeBeatMap writes: a YAML comment that points a YAML language server at SchemaURL. ParseBeatMap ignores it like any other comment.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// ChartSchemaURL is where the JSON Schema of version 1 charts is published. EncodeChart names it in a yaml-language-server comment on the file's first line, so editors, AI tools and chart generators validate and complete charts as they are written.
const ChartSchemaURL = "https://nsgo.games/schemas/chart.v1.json"

// ChartSchemaComment is the first line EncodeChart writes: a YAML comment that points a YAML language server at ChartSchemaURL. ParseChart ignores it like any other comment.
const ChartSchemaComment = "# yaml-language-server: $schema=" + ChartSchemaURL

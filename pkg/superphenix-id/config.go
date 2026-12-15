package superphenixId

// FrameworkPrefix prefixes the Superphenix IDs (SPXIDs) and the names of the project namespaces.
const FrameworkPrefix = "spx"

var effectiveIdContext = "EffectiveId"

func SetEffectiveIdContext(contextName string) {
	effectiveIdContext = contextName
}

func EffectiveIdContext() string {
	return effectiveIdContext
}

import java.util.Properties

val sdk = providers.gradleProperty("sdk")
    .orElse(providers.environmentVariable("ANDROID_HOME"))
    .orElse(providers.provider {
        val local = rootProject.file("local.properties")
        if (!local.isFile) return@provider null
        Properties().apply { local.inputStream().use { load(it) } }.getProperty("sdk.dir")
    })
val jdk = providers.gradleProperty("jdk").orElse(providers.systemProperty("java.home"))
val powershell = providers.gradleProperty("powershell").orElse("powershell.exe")
tasks.register("localTest") {
    group = "verification"
    description = "Run host tests or assemble Android artifacts with -PlocalBackend=ndk."
    val backend = providers.gradleProperty("localBackend").orElse("podman").get()
    dependsOn(
        when (backend) {
            "podman" -> listOf(":field-network:native:localPodmanTest")
            "ndk" -> listOf(":field-network:native:localNdkBuild", ":field-network:android:assembleDebug")
            else -> error("Unknown localBackend; use podman or ndk.")
        }
    )
}
tasks.register<Exec>("devicePackage") {
    group = "distribution"
    description = "Build the paired AIoT-RK3566 deployment and symbols ZIPs with -PreleaseVersion=v1.2.3 or v1.2.3-rc.1."
    dependsOn(":field-network:android:assembleRelease")
    val receipt = providers.gradleProperty("nativeBuildReceipt")
    val version = providers.gradleProperty("releaseVersion")
    val evaluation = providers.gradleProperty("evaluation")
    val keystore = providers.gradleProperty("keystore")
    val alias = providers.gradleProperty("keyAlias").orElse("fieldnet")
    doFirst {
        val signing = when (evaluation.orElse("false").get()) {
            "true" -> {
                require(!keystore.isPresent) { "Use either -Pevaluation=true or -Pkeystore, not both." }
                listOf("-Evaluation")
            }
            "false" -> listOf(
                "-Keystore", file(keystore.orNull ?: error("Set -Pkeystore or -Pevaluation=true.")).absolutePath,
            )
            else -> error("evaluation must be true or false.")
        }
        // The existing release signer may prompt for the keystore password.
        standardInput = System.`in`
        commandLine(
            listOf(
                powershell.get(), "-NoProfile", "-ExecutionPolicy", "RemoteSigned", "-File", "field-network/deploy/Build-Release.ps1",
                "-Version", version.orNull ?: error("Set -PreleaseVersion (e.g. v1.2.3 or v1.2.3-beta)."),
                "-Sdk", sdk.orNull ?: error("Set -Psdk or ANDROID_HOME."),
                "-Jdk", jdk.get(), "-Alias", alias.get(),
                "-UnsignedApk", file("field-network/android/build/outputs/apk/release/android-release-unsigned.apk").absolutePath,
            ) + signing + receipt.map { listOf("-NativeBuildReceipt", file(it).absolutePath) }.getOrElse(emptyList()),
        )
    }
}

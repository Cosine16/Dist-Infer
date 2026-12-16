import java.util.Properties

val sdk = providers.gradleProperty("sdk")
    .orElse(providers.environmentVariable("ANDROID_HOME"))
    .orElse(providers.provider {
        val local = rootProject.file("local.properties")
        if (!local.isFile) return@provider null
        Properties().apply { local.inputStream().use { load(it) } }.getProperty("sdk.dir")
    })

val powershell = providers.gradleProperty("powershell").orElse("powershell.exe")
val podmanImage = "localhost/rk3566-field-network-test:local"
val podmanToolchainImage = providers.gradleProperty("podmanToolchainImage")

val buildTestImage = tasks.register<Exec>("buildTestImage") {
    val offlineImage = podmanToolchainImage.orNull
    val toolchainArgs = if (offlineImage == null) {
        emptyList()
    } else {
        listOf("--pull=never", "--build-arg", "BASE_IMAGE=$offlineImage", "--build-arg", "INSTALL_TOOLCHAIN=0")
    }
    commandLine(
        listOf("podman", "build", "--tag", podmanImage) + toolchainArgs +
            listOf("-f", "Containerfile", "."),
    )
}

val localPodmanTest = tasks.register<Exec>("localPodmanTest") {
    dependsOn(buildTestImage)
    commandLine(
        "podman", "run", "--rm", "--network=none",
        podmanImage, "sh", "-ec",
        "cmake -S /src -B /tmp/fieldnet-build && " +
            "cmake --build /tmp/fieldnet-build --parallel 2 && " +
            "ctest --test-dir /tmp/fieldnet-build --output-on-failure --no-tests=error",
    )
}

val localNdkBuild = tasks.register<Exec>("localNdkBuild") {
    val output = layout.buildDirectory.dir("local-ndk/native")
    doFirst {
        commandLine(
            powershell.get(), "-NoProfile", "-ExecutionPolicy", "RemoteSigned", "-NonInteractive", "-File", "../deploy/Build-Native.ps1",
            "-Sdk", sdk.orNull ?: error("Set -Psdk or ANDROID_HOME."),
            "-OutputDirectory", output.get().asFile.absolutePath,
        )
    }
}

const SEEN_KEY = "lugo.onboarding.offered.v1";

const steps = [
	{
		title: "Lugo setup 1/3: Diagnostics",
		items: [
			["diagnostics.undefinedGlobals", "Undefined globals"],
			["diagnostics.implicitGlobals", "Implicit globals"],
			["diagnostics.unused.local", "Unused local variables"],
			["diagnostics.unused.parameter", "Unused parameters"],
			["diagnostics.shadowing", "Variable shadowing"],
			["diagnostics.typeCheck", "Strict type checking", "May produce false positives in dynamic Lua code"],
		],
	},
	{
		title: "Lugo setup 2/3: Editor",
		items: [
			["features.formatting", "Lua formatter"],
			["features.formatOpinionated", "Opinionated formatting"],
			["inlayHints.parameterNames", "Parameter name hints"],
			["features.codeLens", "Reference counts above functions"],
			["completion.suggestFunctionParams", "Insert function parameters in completions"],
			["telemetry.enabled", "Anonymous crash reporting and telemetry"],
		],
	},
];

async function setup(vscode) {
	const config = vscode.workspace.getConfiguration("lugo");
	const changes = [];
	for (const step of steps) {
		const items = step.items.map(([key, label, description]) => {
			const setting = config.inspect(key);
			return { key, label, description, picked: (setting?.globalValue ?? setting?.defaultValue) === true };
		});
		const selected = await vscode.window.showQuickPick(items, {
			title: step.title,
			placeHolder: "User settings; workspace settings may override them. Saved after the last step.",
			canPickMany: true,
			ignoreFocusOut: true,
		});
		if (!selected) return;
		const keys = new Set(selected.map(item => item.key));
		for (const item of items) {
			const value = keys.has(item.key);
			if (value !== item.picked) changes.push([item.key, value]);
		}
	}
	const choice = await vscode.window.showQuickPick([
		{ label: "Finish setup", description: "Keep the remaining settings as they are", advanced: false },
		{ label: "Open advanced settings", description: "Configure libraries, globals, FiveM, diagnostics and more", advanced: true },
	], { title: "Lugo setup 3/3: Advanced settings (optional)", ignoreFocusOut: true });
	if (!choice) return;
	for (const [key, value] of changes) await config.update(key, value, vscode.ConfigurationTarget.Global);
	if (choice.advanced) await vscode.commands.executeCommand("workbench.action.openSettings", "@ext:FRFlo.lugo-vscode-fivem-enhanced");
	else void vscode.window.showInformationMessage("Lugo setup complete. Run ‘Lugo: Configure Lugo’ to revisit it.");
}

function registerOnboarding(vscode, context) {
	context.subscriptions.push(vscode.commands.registerCommand("lugo.setup", () => setup(vscode)));
	if (!context.globalState.get(SEEN_KEY)) {
		void context.globalState.update(SEEN_KEY, true).then(() =>
			vscode.window.showInformationMessage("Welcome to Lugo! Configure your Lua experience.", "Configure Lugo", "Later")
		).then(choice => {
			if (choice === "Configure Lugo") return setup(vscode);
		}).catch(() => vscode.window.showErrorMessage("Lugo setup could not be opened. Run ‘Lugo: Configure Lugo’ to try again."));
	}
}

module.exports = { setup, registerOnboarding };

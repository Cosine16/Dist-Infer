from agentarts.sdk import AgentArtsRuntimeApp
app = AgentArtsRuntimeApp()

@app.entrypoint
async def handle(payload: dict, context=None):
    return {"response": payload.get("message", ""), "status": "ok"}

if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8080)

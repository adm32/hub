"""Checks the installed hub on Windows the way Home Assistant uses it. It must run with HUB_DRY_RUN
set, so that it only writes down what it would do. Needs the Python package aioesphomeapi."""

import asyncio
import json
import os
import pathlib
import time

from aioesphomeapi import APIClient, BinarySensorInfo, BinarySensorState, ButtonInfo, MediaPlayerCommand, MediaPlayerEntityFeature, MediaPlayerEntityState, MediaPlayerInfo, MediaPlayerState, TextSensorInfo, TextSensorState
from aioesphomeapi.core import InvalidEncryptionKeyAPIError, RequiresEncryptionAPIError

FOLDER = pathlib.Path(os.environ["APPDATA"], "Hub")
OTHER_KEY = "QRTIErOb/fcE9Ukd/5qA3RGYMn0Y+p06U58SCtOXvPc="


def written(what: str) -> int:
    return (FOLDER / "hub.log").read_text(encoding="utf-8").count(what)


def shut_downs() -> int:
    return written("Dry run: shutdown")


async def refused(key: str | None, error: type[Exception]) -> None:
    client = APIClient("127.0.0.1", 6053, None, noise_psk=key)
    try:
        await client.connect(login=True)
    except error:
        print("Refused as expected:", error.__name__)
        return
    raise AssertionError("Connected without the right key")


async def check_player(client: APIClient, player: MediaPlayerInfo, title: TextSensorInfo, use: BinarySensorInfo) -> None:
    # Home Assistant refuses everything that isn't in here
    can = player.feature_flags_compat(client.api_version)
    for feature in ("PLAY", "PAUSE", "STOP", "VOLUME_SET", "VOLUME_STEP", "VOLUME_MUTE"):
        assert MediaPlayerEntityFeature[feature] & can, f"Home Assistant can't use {feature}: {can}"

    states: list[MediaPlayerEntityState] = []
    sensors: dict[int, object] = {}

    def note(state: object) -> None:
        if isinstance(state, MediaPlayerEntityState):
            states.append(state)
        elif isinstance(state, TextSensorState | BinarySensorState):
            sensors[state.key] = state.state

    client.subscribe_states(note)

    async def until(state: MediaPlayerState, volume: float) -> None:
        for _ in range(50):
            if states and states[-1].state == state and abs(states[-1].volume - volume) < 0.01:
                return
            await asyncio.sleep(0.1)
        raise AssertionError(f"The player should be {state} at {volume}: {states}")

    await until(MediaPlayerState.PLAYING, 0.5)
    assert title.name == "Now Playing" and use.name == "In Use" and use.device_class == "occupancy", (title, use)
    assert sensors == {title.key: "A Film", use.key: True}, sensors
    client.media_player_command(player.key, command=MediaPlayerCommand.PAUSE)
    await until(MediaPlayerState.PAUSED, 0.5)
    client.media_player_command(player.key, volume=0.3)
    await until(MediaPlayerState.PAUSED, 0.3)
    client.media_player_command(player.key, command=MediaPlayerCommand.PLAY)
    await until(MediaPlayerState.PLAYING, 0.3)
    print("The player works")


async def check_services(client: APIClient, services: dict) -> None:
    assert sorted(services) == ["close", "media", "open", "watch"], services

    async def ask(service: str, /, **details: str) -> str:
        answer = await client.execute_service(services[service], details, return_response=False)
        print(service, details, answer)
        return "" if answer.success else answer.error_message or "failed"

    assert await ask("open", name="Task Manager", search="") == ""
    assert await ask("open", name="YouTube", search="lo-fi") == ""
    assert written("Dry run: open https://www.youtube.com/results?search_query=lo-fi") == 1
    assert "no program" in await ask("open", name="Something nobody has", search="")
    assert "choose one" in await ask("open", name="Windows", search="")
    assert "isn't open" in await ask("close", name="Something nobody has")
    assert await ask("media", command="+30", app="") == ""
    assert await ask("media", command="explode", app="") != ""
    assert written("Dry run: player skip 30s") == 1
    assert await ask("watch", search="fireplace 4k", kind="long", fullscreen="") == ""
    # GitHub's computers may not get videos from YouTube, then the hub opens the search
    print("The best video:", written("Dry run: open https://www.youtube.com/watch?v="))
    assert written("Dry run: open https://www.youtube.com/watch?v=") + written("search_query=fireplace") == 1
    assert await ask("watch", search="", kind="", fullscreen="") != ""


async def main() -> None:
    deadline = time.monotonic() + 30
    while not (FOLDER / "settings.json").exists():
        assert time.monotonic() < deadline, "The hub didn't start"
        await asyncio.sleep(1)
    await asyncio.sleep(2)
    settings = json.loads((FOLDER / "settings.json").read_text())

    await refused(None, RequiresEncryptionAPIError)
    await refused(OTHER_KEY, InvalidEncryptionKeyAPIError)

    client = APIClient("127.0.0.1", 6053, None, noise_psk=settings["key"])
    await client.connect(login=True)
    info = await client.device_info()
    print(info)
    assert info.mac_address.lower() == settings["mac"]
    entities, services = await client.list_entities_services()
    buttons = {entity.object_id: entity for entity in entities if isinstance(entity, ButtonInfo)}
    print({name: button.name for name, button in buttons.items()})
    assert sorted(buttons) == sorted(["pc_shut_down", "pc_cancel_shut_down", "pc_restart", "pc_show_desktop", "pc_show_windows", "pc_close_window"])
    await check_player(client, *(next(entity for entity in entities if isinstance(entity, kind)) for kind in (MediaPlayerInfo, TextSensorInfo, BinarySensorInfo)))
    await check_services(client, {service.name: service for service in services})

    client.button_command(buttons["pc_shut_down"].key)
    await asyncio.sleep(2)
    client.button_command(buttons["pc_cancel_shut_down"].key)
    await asyncio.sleep(10)
    assert shut_downs() == 0, "Shut down although it was canceled"
    client.button_command(buttons["pc_shut_down"].key)
    await asyncio.sleep(8)
    assert shut_downs() == 0, "Shut down too early"
    await asyncio.sleep(4)
    assert shut_downs() == 1, "Didn't shut down"
    client.button_command(buttons["pc_restart"].key)
    await asyncio.sleep(12)
    assert written('Dry run: shutdown ["/r"') == 1, "Didn't restart"
    await client.disconnect()
    print("All checks passed")


asyncio.run(main())

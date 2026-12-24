"""Checks the installed hub on Windows the way Home Assistant uses it. It must run with HUB_DRY_RUN
set, so that it only writes down that it would shut down. Needs the Python package aioesphomeapi."""

import asyncio
import json
import os
import pathlib
import time

from aioesphomeapi import APIClient, ButtonInfo
from aioesphomeapi.core import InvalidEncryptionKeyAPIError, RequiresEncryptionAPIError

FOLDER = pathlib.Path(os.environ["APPDATA"], "Hub")
OTHER_KEY = "QRTIErOb/fcE9Ukd/5qA3RGYMn0Y+p06U58SCtOXvPc="


def shut_downs() -> int:
    return (FOLDER / "hub.log").read_text().count("Dry run: shutdown")


async def refused(key: str | None, error: type[Exception]) -> None:
    client = APIClient("127.0.0.1", 6053, None, noise_psk=key)
    try:
        await client.connect(login=True)
    except error:
        print("Refused as expected:", error.__name__)
        return
    raise AssertionError("Connected without the right key")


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
    entities, _ = await client.list_entities_services()
    buttons = {entity.object_id: entity for entity in entities if isinstance(entity, ButtonInfo)}
    print({name: button.name for name, button in buttons.items()})
    assert list(buttons) == ["pc_shut_down", "pc_cancel_shut_down"]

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
    await client.disconnect()
    print("All checks passed")


asyncio.run(main())
